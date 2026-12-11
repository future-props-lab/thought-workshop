package storage

import (
	"context"
	"database/sql"
	"errors"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/community"
)

type CommunityReference struct {
	ReferenceTarget
	Publication *string `json:"publication_id"`
}

func communityResolveReferences(ctx context.Context, q tableQuery, access CommunityAccess, source publicationRow, ids []string) ([]CommunityReference, error) {
	result := []CommunityReference{}
	if len(ids) > 100 {
		return result, fault.New(422, "validation_error", "引用查询过多")
	}
	visible, err := visibleArticles(ctx, q, source, access.Actor, "")
	if err != nil {
		return result, err
	}
	if len(visible) == 0 && !access.Actor.Owns(source.Owner) {
		return result, communityMissing()
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		value := CommunityReference{ReferenceTarget: ReferenceTarget{ID: id}}
		var publication string
		err := q.QueryRowContext(ctx, "SELECT p.id FROM thought_publications p JOIN thought_notes n ON n.knowledge_base_id=p.knowledge_base_id AND n.owner_user_id=p.owner_user_id WHERE n.id=? AND n.owner_user_id=? AND p.active=1", id, source.Owner).Scan(&publication)
		if err != nil && err != sql.ErrNoRows {
			return result, err
		}
		if err == nil {
			target, err := getPublication(ctx, q, publication, true)
			if err != nil {
				var public *fault.Error
				if !errors.As(err, &public) || public.Status != 404 {
					return result, err
				}
			} else {
				row, err := articleRole(ctx, q, target, access.Actor, id, false, community.Read)
				if err != nil {
					var public *fault.Error
					if !errors.As(err, &public) || public.Status != 404 {
						return result, err
					}
				} else {
					knowledge, revision := row.Note.KnowledgeID, row.Note.Revision
					value.Available = true
					value.Title = row.Note.Title
					value.Knowledge = &knowledge
					value.Excerpt = row.Note.Excerpt
					value.Revision = &revision
					value.Publication = &publication
				}
			}
		}
		result = append(result, value)
	}
	return result, nil
}
func (s *Store) CommunityReferences(ctx context.Context, access CommunityAccess, id string, ids []string) ([]CommunityReference, error) {
	if err := access.current(ctx); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	pub, err := getPublication(ctx, tx, id, true)
	if err != nil {
		return nil, err
	}
	result, err := communityResolveReferences(ctx, tx, access, pub, ids)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
func (s *Store) CommunityBacklinks(ctx context.Context, access CommunityAccess, id, note string, offset, limit int) ([]CommunityArticle, error) {
	result := []CommunityArticle{}
	if offset < 0 || limit < 1 || limit > 100 {
		return result, fault.New(422, "validation_error", "分页范围无效")
	}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	pub, err := getPublication(ctx, tx, id, true)
	if err != nil {
		return result, err
	}
	if _, err := articleRole(ctx, tx, pub, access.Actor, note, false, community.Read); err != nil {
		return result, err
	}
	directory, err := communityDirectory(ctx, tx, access, pub)
	if err != nil {
		return result, err
	}
	for _, candidate := range directory.Documents {
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM thought_document_references WHERE note_id=? AND target_id=?", candidate.ID, note).Scan(&count); err != nil {
			return result, err
		}
		if count > 0 {
			result = append(result, candidate)
		}
	}
	result = result[min(offset, len(result)):min(offset+limit, len(result))]
	return result, tx.Commit()
}
