package storage

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
)

type CommunityQuery struct {
	Query           string
	Mine, Favorites bool
	Official        *bool
	Offset, Limit   int
}

func (s *Store) CommunityPublications(ctx context.Context, access CommunityAccess, input CommunityQuery) ([]Publication, error) {
	result := []Publication{}
	if input.Offset < 0 || input.Limit < 1 || input.Limit > 48 || utf8.RuneCountInString(input.Query) > 240 {
		return result, fault.New(422, "validation_error", "社区查询范围无效")
	}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	const visible = `EXISTS(SELECT 1 FROM thought_notes n JOIN thought_published_articles c ON c.note_id=n.id AND c.publication_id=p.id LEFT JOIN thought_article_members m ON m.publication_id=p.id AND m.note_id=n.id AND m.user_id=?2 WHERE n.owner_user_id=p.owner_user_id AND n.knowledge_base_id=p.knowledge_base_id AND n.deleted_at IS NULL AND c.active=1 AND (c.visibility='public' OR m.user_id IS NOT NULL OR p.owner_user_id=?1)`
	filter := `k.deleted_at IS NULL AND (` + visible + `) OR p.owner_user_id=?1)`
	args := []any{access.Actor.OwnerID, access.Actor.UserID}
	if input.Mine {
		filter += ` AND p.owner_user_id=?1`
	} else {
		filter += ` AND p.active=1`
	}
	if input.Official != nil {
		filter += " AND p.is_official=?"
		args = append(args, *input.Official)
	}
	if input.Favorites {
		filter += ` AND (EXISTS(SELECT 1 FROM thought_community_favorites f WHERE f.user_id=?2 AND f.resource_id='community/'||p.id) OR (p.is_official=1 AND EXISTS(SELECT 1 FROM thought_official_sources s JOIN thought_notes n ON n.id=s.note_id JOIN thought_community_favorites f ON f.resource_id='official/'||s.library_key WHERE f.user_id=?2 AND n.knowledge_base_id=p.knowledge_base_id AND s.owner_user_id=p.owner_user_id)))`
	}
	term := textutil.Trim(input.Query)
	if term != "" {
		filter += ` AND (p.title LIKE ? ESCAPE '/' OR p.description LIKE ? ESCAPE '/' OR ` + visible + ` AND (n.title LIKE ? ESCAPE '/' OR n.search_text LIKE ? ESCAPE '/')))`
		for range 4 {
			args = append(args, searchLike(term))
		}
	}
	pageArgs := append(slices.Clone(args), input.Limit, input.Offset)
	rows, err := tx.QueryContext(ctx, `SELECT p.id FROM thought_publications p JOIN thought_knowledge_bases k ON k.id=p.knowledge_base_id AND k.owner_user_id=p.owner_user_id WHERE `+filter+` ORDER BY p.updated_at DESC,p.id LIMIT ? OFFSET ?`, pageArgs...)
	if err != nil {
		return result, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return result, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	for _, id := range ids {
		pub, err := getPublication(ctx, tx, id, !input.Mine)
		if err != nil {
			return result, err
		}
		articles, err := visibleArticles(ctx, tx, pub, access.Actor, "")
		if err != nil {
			return result, err
		}
		if len(articles) == 0 && !access.Actor.Owns(pub.Owner) {
			continue
		}
		output, err := publicationOutput(ctx, tx, access, pub, articles)
		if err != nil {
			return result, err
		}
		if term != "" && !strings.Contains(textutil.Fold(output.Title+" "+output.Description), textutil.Fold(term)) {
			matched, err := visibleArticles(ctx, tx, pub, access.Actor, term)
			if err != nil {
				return result, err
			}
			if len(matched) == 0 {
				continue
			}
		}
		result = append(result, output)
	}
	return result, tx.Commit()
}

type CommunityFavorites struct {
	Resources []string `json:"resource_ids"`
}

func communityFavorites(ctx context.Context, q tableQuery, user string) (CommunityFavorites, error) {
	result := CommunityFavorites{Resources: []string{}}
	rows, err := q.QueryContext(ctx, "SELECT resource_id FROM thought_community_favorites WHERE user_id=? ORDER BY resource_id", user)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return result, err
		}
		result.Resources = append(result.Resources, id)
	}
	return result, rows.Err()
}
func (s *Store) CommunityFavorites(ctx context.Context, access CommunityAccess) (CommunityFavorites, error) {
	if err := access.current(ctx); err != nil {
		return CommunityFavorites{}, err
	}
	return communityFavorites(ctx, s.db, access.Actor.UserID)
}
func (s *Store) FavoriteCommunity(ctx context.Context, access CommunityAccess, resource string, favorite bool) (CommunityFavorites, error) {
	result := CommunityFavorites{Resources: []string{}}
	parts := strings.Split(resource, "/")
	if len(parts) != 2 || parts[1] == "" || utf8.RuneCountInString(resource) > 200 || (parts[0] != "official" && parts[0] != "community") {
		return result, fault.New(422, "invalid_resource", "收藏对象无效")
	}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return result, err
	}
	defer unlock()
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if err := access.current(ctx); err != nil {
			return err
		}
		if parts[0] == "community" && favorite {
			pub, err := getPublication(ctx, tx, parts[1], true)
			if err != nil {
				return err
			}
			visible, err := visibleArticles(ctx, tx, pub, access.Actor, "")
			if err != nil {
				return err
			}
			if len(visible) == 0 && !access.Actor.Owns(pub.Owner) {
				return communityMissing()
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM thought_community_favorites WHERE user_id=? AND resource_id=?", access.Actor.UserID, resource); err != nil {
			return err
		}
		if parts[0] == "community" && !favorite {
			pub, err := getPublication(ctx, tx, parts[1], false)
			if err != nil {
				return err
			}
			if pub.Official {
				if _, err := tx.ExecContext(ctx, "DELETE FROM thought_community_favorites WHERE user_id=? AND resource_id IN (SELECT 'official/'||s.library_key FROM thought_official_sources s JOIN thought_notes n ON n.id=s.note_id WHERE n.knowledge_base_id=? AND s.owner_user_id=?)", access.Actor.UserID, pub.Knowledge, pub.Owner); err != nil {
					return err
				}
			}
		}
		if favorite {
			if _, err := tx.ExecContext(ctx, "INSERT INTO thought_community_favorites(user_id,resource_id) VALUES(?,?)", access.Actor.UserID, resource); err != nil {
				return err
			}
		}
		result, err = communityFavorites(ctx, tx, access.Actor.UserID)
		return err
	})
	return result, err
}

type CommunityManagement struct {
	Directory Directory         `json:"directory"`
	Config    PublicationConfig `json:"config"`
}

func (s *Store) CommunityManagement(ctx context.Context, access CommunityAccess, id string) (CommunityManagement, error) {
	var result CommunityManagement
	if err := access.current(ctx); err != nil {
		return result, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	pub, err := getPublication(ctx, tx, id, false)
	if err != nil {
		return result, err
	}
	if !access.Actor.Owns(pub.Owner) {
		return result, communityMissing()
	}
	result.Config, err = publicationConfig(ctx, tx, access, pub.Owner, pub.Knowledge)
	if err != nil {
		return result, err
	}
	result.Directory, err = directory(ctx, tx, pub.Owner, pub.Knowledge)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
