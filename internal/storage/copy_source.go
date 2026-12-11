package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

type DuplicateSnapshot struct {
	KnowledgeRevision int64            `json:"knowledge_revision"`
	Revisions         map[string]int64 `json:"revisions"`
}
type copySource struct {
	Knowledge KnowledgeBase
	Notes     []Note
}

func readCopySource(ctx context.Context, q tableQuery, owner, id string, subtree bool) (copySource, error) {
	var result copySource
	root, _, err := loadNote(ctx, q, owner, id)
	if err != nil {
		return result, err
	}
	if root.Home || root.Deleted != nil {
		return result, fault.New(422, "thought_error", "首页或回收站文档不能复制")
	}
	result.Knowledge, err = loadKnowledge(ctx, q, owner, root.KnowledgeID, false)
	if err != nil {
		return result, err
	}
	ids := []string{id}
	if subtree {
		rows, err := q.QueryContext(ctx, "SELECT id,parent_id FROM thought_notes WHERE owner_user_id=? AND knowledge_base_id=? AND deleted_at IS NULL AND is_home=0 ORDER BY position,id", owner, root.KnowledgeID)
		if err != nil {
			return result, err
		}
		children := map[string][]string{}
		for rows.Next() {
			var child string
			var parent sql.NullString
			if err := rows.Scan(&child, &parent); err != nil {
				rows.Close()
				return result, err
			}
			if parent.Valid {
				children[parent.String] = append(children[parent.String], child)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return result, err
		}
		seen := map[string]bool{id: true}
		for i := 0; i < len(ids); i++ {
			for _, child := range children[ids[i]] {
				if !seen[child] {
					seen[child] = true
					ids = append(ids, child)
				}
			}
			if len(ids) > 10000 {
				return result, fault.New(422, "capacity", "一次最多复制 10,000 篇文档")
			}
		}
	}
	size := 0
	for _, id := range ids {
		note, _, err := loadNote(ctx, q, owner, id)
		if err != nil {
			return result, err
		}
		size += len(note.Document)
		if size > 256<<20 {
			return result, fault.New(422, "capacity", "复制内容超过单次容量，请缩小子树")
		}
		result.Notes = append(result.Notes, note)
	}
	return result, nil
}
func (source copySource) snapshot() DuplicateSnapshot {
	result := DuplicateSnapshot{KnowledgeRevision: source.Knowledge.Revision, Revisions: map[string]int64{}}
	for _, note := range source.Notes {
		result.Revisions[note.ID] = note.Revision
	}
	return result
}
func (s *Store) CopySnapshot(ctx context.Context, owner, id string, subtree bool) (DuplicateSnapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return DuplicateSnapshot{}, err
	}
	defer tx.Rollback()
	source, err := readCopySource(ctx, tx, owner, id, subtree)
	if err != nil {
		return DuplicateSnapshot{}, err
	}
	return source.snapshot(), tx.Commit()
}

type tableCopyHistory struct {
	Revision   int64
	State      multitable.Snapshot
	Checkpoint bool
	Author     *string
	Created    string
}
type tableCopy struct {
	State              multitable.Snapshot
	History            []tableCopyHistory
	IDs, Assets, Notes []string
}

func readTableCopy(ctx context.Context, q tableQuery, note Note) (tableCopy, error) {
	result := tableCopy{}
	state, err := tableSnapshot(ctx, q, note.ID)
	if err != nil {
		return result, err
	}
	result.State = state
	result.IDs = state.EntityIDs()
	result.Assets = state.AssetIDs()
	result.Notes = state.NoteIDs()
	rows, err := q.QueryContext(ctx, "SELECT revision,changes,checkpoint,author_id,CAST(created_at AS TEXT) FROM thought_data_changes WHERE note_id=? ORDER BY revision", note.ID)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	entities := map[string]json.RawMessage{}
	last := int64(-1)
	for rows.Next() {
		var row tableCopyHistory
		var changes string
		var checkpoint, author sql.NullString
		if err := rows.Scan(&row.Revision, &changes, &checkpoint, &author, &row.Created); err != nil {
			return result, err
		}
		if row.Revision <= last || row.Revision > note.Revision {
			return result, fault.New(422, "invalid_history", "表格历史修订号无效")
		}
		last = row.Revision
		row.Checkpoint = checkpoint.Valid && checkpoint.String != "null"
		row.Author = optional(author)
		if row.Checkpoint {
			row.State, err = multitable.DecodeSnapshot([]byte(checkpoint.String))
			if err != nil {
				return result, err
			}
			entities, err = multitable.Entities(row.State)
			if err != nil {
				return result, err
			}
		} else {
			var delta []multitable.Change
			if err := json.Unmarshal([]byte(changes), &delta); err != nil {
				return result, err
			}
			for _, change := range delta {
				if len(change.After) == 0 || bytes.Equal(bytes.TrimSpace(change.After), []byte("null")) {
					delete(entities, change.Key)
				} else {
					entities[change.Key] = change.After
				}
			}
			row.State, err = multitable.FromEntities(entities)
			if err != nil {
				return result, err
			}
		}
		result.History = append(result.History, row)
		result.IDs = append(result.IDs, row.State.EntityIDs()...)
		result.Assets = append(result.Assets, row.State.AssetIDs()...)
		result.Notes = append(result.Notes, row.State.NoteIDs()...)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if len(result.History) == 0 {
		return result, fault.New(422, "invalid_history", "表格历史缺少起点")
	}
	current, err := multitable.Entities(result.State)
	if err != nil {
		return result, err
	}
	if !multitable.Equal(current, entities) {
		return result, fault.New(422, "invalid_history", "表格历史与当前状态不一致")
	}
	for _, ids := range []*[]string{&result.IDs, &result.Assets, &result.Notes} {
		slices.Sort(*ids)
		*ids = slices.Compact(*ids)
	}
	return result, nil
}
