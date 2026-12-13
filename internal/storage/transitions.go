package storage

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func (s *Store) TransitionKnowledge(ctx context.Context, owner, id, request string, expected int64, restore bool, refresh func(context.Context) error) (KnowledgeBase, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return KnowledgeBase{}, err
	}
	defer unlock()
	hash, err := fingerprint(map[string]any{"expected_revision": expected, "restore": restore})
	if err != nil {
		return KnowledgeBase{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-knowledge-transition", Resource: id, Request: request, Fingerprint: hash}
	change := newKnowledgeWrite(ctx, scope, refresh, func(_ operations.Query, saved KnowledgeBase) error {
		if saved.ID != id || saved.Revision != expected+1 || (saved.Deleted == nil) != restore {
			return fault.New(503, "invalid_transition_receipt", "知识库操作回执不匹配")
		}
		return nil
	})
	if result, found, err := change.start(ctx, s.db); found || err != nil {
		return result, err
	}
	return change.commit(ctx, s, nil, func(tx *sql.Tx) (KnowledgeBase, error) {
		if _, err := reserveKnowledge(ctx, tx, owner, id, expected, true); err != nil {
			return KnowledgeBase{}, err
		}
		var deleted *string
		if !restore {
			stamp := now()
			deleted = &stamp
		}
		if err := operations.RequireProjectUpdate(tx.ExecContext(ctx, "UPDATE thought_knowledge_bases SET deleted_at=? WHERE owner_user_id=? AND id=? AND revision=?", deleted, owner, id, expected+1)); err != nil {
			return KnowledgeBase{}, err
		}
		if !restore {
			if err := unpublishKnowledge(ctx, tx, owner, id); err != nil {
				return KnowledgeBase{}, err
			}
		}
		return loadKnowledge(ctx, tx, owner, id, true)
	})
}

// A knowledge base can have at most one publication. Missing is valid, but
// skipping an existing publication must roll back the whole transition.
func unpublishKnowledge(ctx context.Context, tx *sql.Tx, owner, id string) error {
	var revision int64
	err := tx.QueryRowContext(ctx, "SELECT revision FROM thought_publications WHERE owner_user_id=? AND knowledge_base_id=?", owner, id).Scan(&revision)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return operations.RequireProjectUpdate(tx.ExecContext(ctx, "UPDATE thought_publications SET active=0,revision=revision+1 WHERE owner_user_id=? AND knowledge_base_id=? AND revision=?", owner, id, revision))
}

func siblings(ctx context.Context, tx *sql.Tx, owner, knowledge string, parent *string, exclude string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id FROM thought_notes WHERE owner_user_id=? AND knowledge_base_id=? AND parent_id IS ? AND is_home=0 AND deleted_at IS NULL AND id!=? ORDER BY position,id", owner, knowledge, parent, exclude)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result = append(result, id)
	}
	return result, rows.Err()
}
func reorder(ctx context.Context, tx *sql.Tx, owner string, ids []string) error {
	for position, id := range ids {
		if err := operations.RequireProjectUpdate(tx.ExecContext(ctx, "UPDATE thought_notes SET position=? WHERE owner_user_id=? AND id=?", position, owner, id)); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) TransitionNote(ctx context.Context, owner, id, request string, expected, knowledgeRevision int64, action string, cascade bool, refresh func(context.Context) error) (Note, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return Note{}, err
	}
	defer unlock()
	if expected < 0 || knowledgeRevision < 0 || (action != "trash" && action != "restore" && action != "purge") {
		return Note{}, fault.New(422, "validation_error", "笔记操作或修订版本无效")
	}
	if action == "purge" && cascade {
		return Note{}, fault.New(422, "thought_cascade_purge_unavailable", "不支持级联永久删除")
	}
	hash, err := fingerprint(map[string]any{"expected_revision": expected, "expected_knowledge_revision": knowledgeRevision, "action": action, "cascade_children": cascade})
	if err != nil {
		return Note{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-note-transition", Resource: id, Request: request, Fingerprint: hash}
	change := newKnowledgeWrite(ctx, scope, refresh, func(_ operations.Query, saved Note) error {
		if action == "purge" || saved.ID != id || saved.Home || saved.Revision != expected+1 || (saved.Deleted != nil) != (action == "trash") {
			return fault.New(503, "invalid_transition_receipt", "文档操作回执不匹配")
		}
		return nil
	})
	change.eraseResult = action == "purge"
	if saved, found, err := change.start(ctx, s.db); found || err != nil {
		return saved, err
	}
	current, _, err := loadNote(ctx, s.db, owner, id)
	if err != nil {
		return current, err
	}
	if current.Home {
		return Note{}, fault.New(422, "thought_error", "首页不能单独删除或恢复")
	}
	if current.Revision != expected {
		return current, fault.Revision(expected, current.Revision, current)
	}
	if action == "purge" && current.Deleted == nil {
		return Note{}, fault.New(409, "note_not_trashed", "只能永久删除回收站笔记")
	}
	changes := []referenceOutcome{}
	if action == "purge" {
		changes = append(changes, referenceOutcome{Kind: "note", ID: id, Expected: expected, Revision: expected + 1, Deleted: true, Assets: []string{}})
	}
	return change.commit(ctx, s, changes, func(tx *sql.Tx) (Note, error) {
		fresh, _, err := loadNote(ctx, tx, owner, id)
		if err != nil {
			return fresh, err
		}
		if fresh.Home {
			return Note{}, fault.New(422, "thought_error", "首页不能单独删除或恢复")
		}
		if fresh.Revision != expected {
			return fresh, fault.Revision(expected, fresh.Revision, fresh)
		}
		if _, err := reserveKnowledge(ctx, tx, owner, fresh.KnowledgeID, knowledgeRevision, false); err != nil {
			return Note{}, err
		}
		if action == "purge" {
			if fresh.Deleted == nil {
				return Note{}, fault.New(409, "note_not_trashed", "只能永久删除回收站笔记")
			}
			var count int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM thought_sync_tasks WHERE owner_user_id=? AND note_id=? AND status IN ('running','needs_review')", owner, id).Scan(&count); err != nil {
				return Note{}, err
			}
			if count > 0 {
				return Note{}, fault.New(409, "external_sync_unresolved", "外部同步尚未结束，请先核对并结束任务后再永久删除")
			}
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM thought_notes WHERE parent_id=? AND owner_user_id!=?", id, owner).Scan(&count); err != nil {
				return Note{}, err
			}
			if count > 0 {
				return Note{}, fault.New(409, "scope_mismatch", "子文档归属冲突，不能执行级联关系修改")
			}
			if err := operations.RequireProjectUpdate(tx.ExecContext(ctx, "DELETE FROM thought_notes WHERE owner_user_id=? AND id=? AND revision=?", owner, id, expected)); err != nil {
				return Note{}, err
			}
			if err := eraseNoteReceipts(ctx, tx, scope, fresh.KnowledgeID); err != nil {
				return Note{}, err
			}
			return fresh, nil
		}
		if action == "restore" {
			if err := operations.RequireProjectUpdate(tx.ExecContext(ctx, "UPDATE thought_notes SET deleted_at=NULL,updated_at=?,revision=revision+1 WHERE owner_user_id=? AND id=? AND revision=?", now(), owner, id, expected)); err != nil {
				return Note{}, err
			}
			result, _, err := loadNote(ctx, tx, owner, id)
			return result, err
		}
		if fresh.Deleted != nil {
			return fresh, fault.New(409, "note_deleted", "笔记已经移入回收站")
		}
		targets := []string{id}
		if cascade {
			rows, err := tx.QueryContext(ctx, `WITH RECURSIVE tree(id) AS (SELECT ? UNION SELECT n.id FROM thought_notes n JOIN tree t ON n.parent_id=t.id WHERE n.owner_user_id=? AND n.knowledge_base_id=? AND n.is_home=0 AND n.deleted_at IS NULL) SELECT id FROM tree`, id, owner, fresh.KnowledgeID)
			if err != nil {
				return Note{}, err
			}
			targets = []string{}
			for rows.Next() {
				var child string
				if err := rows.Scan(&child); err != nil {
					rows.Close()
					return Note{}, err
				}
				targets = append(targets, child)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return Note{}, err
			}
		} else {
			if _, err := tx.ExecContext(ctx, "UPDATE thought_notes SET parent_id=?,revision=revision+1,updated_at=? WHERE owner_user_id=? AND knowledge_base_id=? AND parent_id=? AND deleted_at IS NULL", fresh.ParentID, now(), owner, fresh.KnowledgeID, id); err != nil {
				return Note{}, err
			}
		}
		for _, target := range targets {
			if err := operations.RequireProjectUpdate(tx.ExecContext(ctx, "UPDATE thought_notes SET deleted_at=?,updated_at=?,revision=revision+1 WHERE owner_user_id=? AND id=? AND deleted_at IS NULL", now(), now(), owner, target)); err != nil {
				return Note{}, err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE thought_published_articles SET active=0,revision=revision+1 WHERE note_id=?", target); err != nil {
				return Note{}, err
			}
		}
		ids, err := siblings(ctx, tx, owner, fresh.KnowledgeID, fresh.ParentID, "")
		if err != nil {
			return Note{}, err
		}
		if err := reorder(ctx, tx, owner, ids); err != nil {
			return Note{}, err
		}
		result, _, err := loadNote(ctx, tx, owner, id)
		return result, err
	})
}
