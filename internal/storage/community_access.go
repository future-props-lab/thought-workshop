package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/community"
)

type CommunityAccess struct {
	Actor    community.Actor
	Profiles func(context.Context, []string, []string) ([]community.Profile, error)
	Refresh  func(context.Context) error
}

func (access CommunityAccess) current(ctx context.Context) error {
	if access.Actor.UserID == "" || access.Actor.OwnerID == "" || access.Refresh == nil {
		return fault.New(503, "account_directory_unavailable", "账号目录尚未连接")
	}
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return access.Refresh(check)
}
func (access CommunityAccess) profiles(ctx context.Context, ids, names []string) ([]community.Profile, error) {
	if len(ids) == 0 && len(names) == 0 {
		return []community.Profile{}, nil
	}
	if access.Profiles == nil {
		return nil, fault.New(503, "account_directory_unavailable", "账号目录尚未连接")
	}
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return access.Profiles(check, ids, names)
}
func communityMissing() error { return fault.New(404, "not_found", "内容不存在或不可访问") }

type publicationRow struct {
	ID, Owner, Knowledge, Publisher, Title, Description string
	Cover                                               *string
	Active, Official, ReadOnly                          bool
	Editable                                            []string
	Revision                                            int64
	Updated                                             string
}

func scanPublication(row scanner) (publicationRow, error) {
	var result publicationRow
	var cover sql.NullString
	var roles string
	err := row.Scan(&result.ID, &result.Owner, &result.Knowledge, &result.Publisher, &result.Title, &result.Description, &cover, &result.Active, &result.Official, &result.ReadOnly, &roles, &result.Revision, &result.Updated)
	if err == sql.ErrNoRows {
		return result, communityMissing()
	}
	if err != nil {
		return result, err
	}
	if err := json.Unmarshal([]byte(roles), &result.Editable); err != nil {
		return result, err
	}
	if result.Editable == nil {
		result.Editable = []string{}
	}
	result.Cover = optional(cover)
	result.Updated = timestamp(result.Updated)
	return result, nil
}

const publicationColumns = "p.id,p.owner_user_id,p.knowledge_base_id,p.publisher_id,p.title,p.description,p.cover_asset_id,p.active,p.is_official,p.read_only,p.editable_platform_roles,p.revision,CAST(p.updated_at AS TEXT)"

func getPublication(ctx context.Context, q query, id string, active bool) (publicationRow, error) {
	filter := ""
	if active {
		filter = " AND p.active=1"
	}
	return scanPublication(q.QueryRowContext(ctx, "SELECT "+publicationColumns+" FROM thought_publications p JOIN thought_knowledge_bases k ON k.id=p.knowledge_base_id AND k.owner_user_id=p.owner_user_id WHERE p.id=? AND k.deleted_at IS NULL"+filter, id))
}
func (pub publicationRow) policy() community.Policy {
	return community.Policy{OwnerID: pub.Owner, ReadOnly: pub.ReadOnly, EditableRoles: pub.Editable}
}

type publishedRow struct {
	Note       Note
	Role       community.Role
	Visibility string
	Active     bool
	Revision   int64
}

func articleRole(ctx context.Context, q query, pub publicationRow, actor community.Actor, note string, inactive bool, level community.Role) (publishedRow, error) {
	var result publishedRow
	var member sql.NullString
	err := q.QueryRowContext(ctx, "SELECT c.visibility,c.active,c.revision,m.role FROM thought_published_articles c LEFT JOIN thought_article_members m ON m.publication_id=c.publication_id AND m.note_id=c.note_id AND m.user_id=? WHERE c.publication_id=? AND c.note_id=?", actor.UserID, pub.ID, note).Scan(&result.Visibility, &result.Active, &result.Revision, &member)
	if err == sql.ErrNoRows {
		return result, communityMissing()
	}
	if err != nil {
		return result, err
	}
	if !inactive && !result.Active {
		return result, communityMissing()
	}
	original := community.Role("")
	if actor.Owns(pub.Owner) {
		original = community.Manage
	}
	result.Role = community.EffectiveRole(pub.policy(), actor, original, community.Role(member.String), result.Visibility)
	if result.Role.Rank() < level.Rank() || result.Role == "" {
		return result, communityMissing()
	}
	result.Note, _, err = loadNote(ctx, q, pub.Owner, note)
	if err != nil {
		return result, err
	}
	if result.Note.KnowledgeID != pub.Knowledge || result.Note.Deleted != nil {
		return result, communityMissing()
	}
	return result, nil
}
func visibleArticles(ctx context.Context, q tableQuery, pub publicationRow, actor community.Actor, term string) ([]publishedRow, error) {
	result := []publishedRow{}
	rows, err := q.QueryContext(ctx, `SELECT n.id FROM thought_notes n JOIN thought_published_articles c ON c.note_id=n.id AND c.publication_id=? LEFT JOIN thought_article_members m ON m.publication_id=c.publication_id AND m.note_id=c.note_id AND m.user_id=? WHERE n.owner_user_id=? AND n.knowledge_base_id=? AND n.deleted_at IS NULL AND c.active=1 AND (c.visibility='public' OR m.user_id IS NOT NULL OR ?=1) AND (n.title LIKE ? ESCAPE '/' OR n.search_text LIKE ? ESCAPE '/') ORDER BY n.position,n.id`, pub.ID, actor.UserID, pub.Owner, pub.Knowledge, actor.Owns(pub.Owner), searchLike(term), searchLike(term))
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
		row, err := articleRole(ctx, q, pub, actor, id, false, community.Read)
		if err != nil {
			return result, err
		}
		result = append(result, row)
	}
	return result, nil
}
