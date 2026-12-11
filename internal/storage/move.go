package storage

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func (s *Store) Move(ctx context.Context, owner, knowledge, request, item string, expected int64, parent, before *string) (Directory, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return Directory{}, err
	}
	defer unlock()
	hash, err := fingerprint(map[string]any{"expected_revision": expected, "item_id": item, "parent_id": parent, "before_id": before})
	if err != nil {
		return Directory{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-directory-move", Resource: knowledge, Request: request, Fingerprint: hash}
	return perform(ctx, s, scope, nil, func(tx *sql.Tx) (Directory, error) {
		if _, err := reserveKnowledge(ctx, tx, owner, knowledge, expected, false); err != nil {
			return Directory{}, err
		}
		if err := parentExists(ctx, tx, owner, knowledge, parent); err != nil {
			return Directory{}, err
		}
		current, _, err := loadNote(ctx, tx, owner, item)
		if err != nil {
			return Directory{}, err
		}
		if current.KnowledgeID != knowledge || current.Home || current.Deleted != nil {
			return Directory{}, fault.New(422, "thought_error", "文档不能移动到该位置")
		}
		seen := map[string]bool{item: true}
		ancestor := parent
		for ancestor != nil {
			if seen[*ancestor] {
				return Directory{}, fault.New(422, "thought_error", "不能将文档移入自身或子文档")
			}
			seen[*ancestor] = true
			row, _, err := loadNote(ctx, tx, owner, *ancestor)
			if err != nil {
				return Directory{}, err
			}
			if row.KnowledgeID != knowledge || row.Home || row.Deleted != nil {
				return Directory{}, fault.New(404, "not_found", "父文档不存在")
			}
			ancestor = row.ParentID
		}
		ids, err := siblings(ctx, tx, owner, knowledge, parent, item)
		if err != nil {
			return Directory{}, err
		}
		index := len(ids)
		if before != nil {
			index = -1
			for i, id := range ids {
				if id == *before {
					index = i
					break
				}
			}
			if index < 0 {
				return Directory{}, fault.New(422, "thought_error", "排序目标不存在或不在同一目录")
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE thought_notes SET parent_id=?,revision=revision+1,updated_at=? WHERE owner_user_id=? AND id=?", parent, now(), owner, item); err != nil {
			return Directory{}, err
		}
		ids = append(ids, "")
		copy(ids[index+1:], ids[index:])
		ids[index] = item
		if err := reorder(ctx, tx, owner, ids); err != nil {
			return Directory{}, err
		}
		return directoryIn(ctx, tx, owner, knowledge)
	})
}
func directoryIn(ctx context.Context, tx *sql.Tx, owner, id string) (Directory, error) {
	result := Directory{Documents: []NoteSummary{}}
	knowledge, err := loadKnowledge(ctx, tx, owner, id, false)
	if err != nil {
		return result, err
	}
	result.Knowledge = knowledge
	rows, err := tx.QueryContext(ctx, "SELECT "+noteColumns+" FROM thought_notes n WHERE n.owner_user_id=? AND n.knowledge_base_id=? AND n.deleted_at IS NULL AND n.is_home=0 ORDER BY n.position,n.id", owner, id)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		note, _, err := scanNote(rows)
		if err != nil {
			return result, err
		}
		result.Documents = append(result.Documents, note.NoteSummary)
	}
	return result, rows.Err()
}
