package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

const backupManifestLimit = 32 << 20

type backupAsset struct {
	ID          string `json:"id"`
	Path        string `json:"path"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
}
type backupTableChange struct {
	Revision   int64                `json:"revision"`
	Changes    []multitable.Change  `json:"changes"`
	Checkpoint *multitable.Snapshot `json:"checkpoint"`
	Author     *string              `json:"author_id"`
	Created    string               `json:"created_at"`
}
type backupTable struct {
	State    multitable.Snapshot `json:"state"`
	Revision int64               `json:"revision"`
	History  []backupTableChange `json:"history"`
}
type backupPayload struct {
	Format      string                 `json:"format"`
	Version     int                    `json:"version"`
	Multitables map[string]backupTable `json:"multitables"`
	Templates   []Template             `json:"templates"`
	Checkpoints []Checkpoint           `json:"checkpoints"`
	History     []HistorySnapshot      `json:"history"`
	Knowledge   []KnowledgeBase        `json:"knowledge_bases"`
	Folders     []any                  `json:"folders"`
	Notes       []Note                 `json:"notes"`
	Assets      []backupAsset          `json:"assets"`
}

// backupSnapshot holds a single Thought-owned read transaction. File bodies
// are copied after it closes, against the exact public Assets descriptions.
func (s *Store) backupSnapshot(ctx context.Context, owner, knowledge string) (backupPayload, []string, error) {
	payload := backupPayload{Format: "thought-workshop-backup", Version: 9, Multitables: map[string]backupTable{}, Templates: []Template{}, Checkpoints: []Checkpoint{}, History: []HistorySnapshot{}, Knowledge: []KnowledgeBase{}, Folders: []any{}, Notes: []Note{}, Assets: []backupAsset{}}
	ids := map[string]bool{}
	budget := 0
	add := func(value any) error {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		budget += len(raw)
		if budget > backupManifestLimit {
			return fault.New(413, "backup_capacity", "备份清单超过大小限制")
		}
		return nil
	}
	addDocument := func(raw json.RawMessage) error {
		doc, err := document.ReadStored(raw)
		if err != nil {
			return err
		}
		for _, id := range fileIDs(doc) {
			ids[id] = true
		}
		return nil
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return payload, nil, err
	}
	defer tx.Rollback()
	filter, args := "", []any{owner}
	if knowledge != "" {
		filter = " AND id=?"
		args = append(args, knowledge)
	}
	rows, err := tx.QueryContext(ctx, "SELECT id FROM thought_knowledge_bases WHERE owner_user_id=?"+filter+" ORDER BY (deleted_at IS NOT NULL),updated_at DESC,id", args...)
	if err != nil {
		return payload, nil, err
	}
	knowledgeIDs := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return payload, nil, err
		}
		knowledgeIDs = append(knowledgeIDs, id)
		if len(knowledgeIDs) > 10000 {
			rows.Close()
			return payload, nil, fault.New(413, "backup_capacity", "知识库数量超过备份限制")
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return payload, nil, err
	}
	if knowledge != "" && len(knowledgeIDs) == 0 {
		return payload, nil, fault.New(404, "not_found", "知识库不存在")
	}
	for _, id := range knowledgeIDs {
		row, err := loadKnowledge(ctx, tx, owner, id, true)
		if err != nil {
			return payload, nil, err
		}
		row.Preview, err = knowledgePreview(ctx, tx, owner, id)
		if err != nil {
			return payload, nil, err
		}
		if row.CoverID != nil {
			ids[*row.CoverID] = true
		}
		if err := add(row); err != nil {
			return payload, nil, err
		}
		payload.Knowledge = append(payload.Knowledge, row)
	}
	filter, args = "", []any{owner, owner}
	if knowledge != "" {
		filter = " AND k.id=?"
		args = append(args, knowledge)
	}
	rows, err = tx.QueryContext(ctx, "SELECT "+noteColumns+" FROM thought_notes n JOIN thought_knowledge_bases k ON k.id=n.knowledge_base_id WHERE n.owner_user_id=? AND k.owner_user_id=?"+filter+" ORDER BY n.id", args...)
	if err != nil {
		return payload, nil, err
	}
	for rows.Next() {
		row, _, err := scanNote(rows)
		if err != nil {
			rows.Close()
			return payload, nil, err
		}
		if err := add(row); err != nil {
			rows.Close()
			return payload, nil, err
		}
		if err := addDocument(row.Document); err != nil {
			rows.Close()
			return payload, nil, err
		}
		payload.Notes = append(payload.Notes, row)
		if len(payload.Notes) > 10000 {
			rows.Close()
			return payload, nil, fault.New(413, "backup_capacity", "文档数量超过备份限制")
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return payload, nil, err
	}
	for _, note := range payload.Notes {
		rows, err = tx.QueryContext(ctx, "SELECT "+historyColumns+" FROM thought_note_history WHERE note_id=? ORDER BY revision", note.ID)
		if err != nil {
			return payload, nil, err
		}
		for rows.Next() {
			row, err := scanHistory(rows)
			if err != nil {
				rows.Close()
				return payload, nil, err
			}
			if err := add(row); err != nil {
				rows.Close()
				return payload, nil, err
			}
			if err := addDocument(row.Document); err != nil {
				rows.Close()
				return payload, nil, err
			}
			payload.History = append(payload.History, row)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return payload, nil, err
		}
		rows, err = tx.QueryContext(ctx, "SELECT "+checkpointColumns+" FROM thought_checkpoints WHERE note_id=? ORDER BY id", note.ID)
		if err != nil {
			return payload, nil, err
		}
		for rows.Next() {
			row, err := scanCheckpoint(rows)
			if err != nil {
				rows.Close()
				return payload, nil, err
			}
			if err := add(row); err != nil {
				rows.Close()
				return payload, nil, err
			}
			payload.Checkpoints = append(payload.Checkpoints, row)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return payload, nil, err
		}
		if note.Kind == "multitable" {
			row, pins, err := backupTables(ctx, tx, note, backupManifestLimit-budget)
			if err != nil {
				return payload, nil, err
			}
			if err := add(row); err != nil {
				return payload, nil, err
			}
			payload.Multitables[note.ID] = row
			for _, id := range pins {
				ids[id] = true
			}
		}
	}
	if knowledge == "" {
		rows, err = tx.QueryContext(ctx, "SELECT "+templateColumns+" FROM thought_templates WHERE owner_user_id=? ORDER BY id", owner)
		if err != nil {
			return payload, nil, err
		}
		for rows.Next() {
			row, err := scanTemplate(rows)
			if err != nil {
				rows.Close()
				return payload, nil, err
			}
			if err := add(row); err != nil {
				rows.Close()
				return payload, nil, err
			}
			if err := addDocument(row.Document); err != nil {
				rows.Close()
				return payload, nil, err
			}
			if row.Multitable != nil {
				for _, id := range row.Multitable.AssetIDs() {
					ids[id] = true
				}
			}
			payload.Templates = append(payload.Templates, row)
			if len(payload.Templates) > 10000 {
				rows.Close()
				return payload, nil, fault.New(413, "backup_capacity", "模板数量超过备份限制")
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return payload, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return payload, nil, err
	}
	result := make([]string, 0, len(ids))
	for id := range ids {
		result = append(result, id)
	}
	slices.Sort(result)
	return payload, result, nil
}

func backupTables(ctx context.Context, q tableQuery, note Note, remaining int) (backupTable, []string, error) {
	result := backupTable{Revision: note.Revision, History: []backupTableChange{}}
	state, err := tableSnapshot(ctx, q, note.ID)
	if err != nil {
		return result, nil, err
	}
	result.State = state
	encoded, err := json.Marshal(state)
	if err != nil {
		return result, nil, err
	}
	remaining -= len(encoded)
	if remaining < 0 {
		return result, nil, fault.New(413, "backup_capacity", "备份清单超过大小限制")
	}
	pins := map[string]bool{}
	for _, id := range state.AssetIDs() {
		pins[id] = true
	}
	entities := map[string]json.RawMessage{}
	last := int64(-1)
	rows, err := q.QueryContext(ctx, "SELECT revision,changes,checkpoint,author_id,CAST(created_at AS TEXT) FROM thought_data_changes WHERE note_id=? ORDER BY revision", note.ID)
	if err != nil {
		return result, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return result, nil, err
		}
		var row backupTableChange
		var raw string
		var checkpoint, author sql.NullString
		if err := rows.Scan(&row.Revision, &raw, &checkpoint, &author, &row.Created); err != nil {
			return result, nil, err
		}
		if row.Revision <= last || row.Revision > note.Revision {
			return result, nil, fault.New(422, "invalid_history", "表格历史修订号无效")
		}
		last = row.Revision
		if len(raw)+len(checkpoint.String) > remaining {
			return result, nil, fault.New(413, "backup_capacity", "备份清单超过大小限制")
		}
		if err := json.Unmarshal([]byte(raw), &row.Changes); err != nil {
			return result, nil, err
		}
		if row.Changes == nil {
			row.Changes = []multitable.Change{}
		}
		for i := range row.Changes {
			for _, target := range []*json.RawMessage{&row.Changes[i].Before, &row.Changes[i].After} {
				if len(*target) == 0 || bytes.Equal(bytes.TrimSpace(*target), []byte("null")) {
					*target = json.RawMessage("null")
					continue
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(*target, &fields); err != nil {
					return result, nil, err
				}
				name := "RecordSpec"
				if _, ok := fields["fields"]; ok {
					name = "TableSpec"
				}
				value, err := multitable.NormalizeTransport(name, *target)
				if err != nil {
					return result, nil, err
				}
				*target = value
			}
		}
		if checkpoint.Valid && checkpoint.String != "null" {
			value, err := multitable.DecodeSnapshot([]byte(checkpoint.String))
			if err != nil {
				return result, nil, err
			}
			row.Checkpoint = &value
			entities, err = backupEntities(value)
			if err != nil {
				return result, nil, err
			}
		} else {
			for _, change := range row.Changes {
				prior, found := entities[change.Key]
				if (!found && !bytes.Equal(change.Before, []byte("null"))) || (found && !multitable.Equal(prior, change.Before)) {
					return result, nil, fault.New(422, "invalid_history", "表格历史链不完整")
				}
				if bytes.Equal(change.After, []byte("null")) {
					delete(entities, change.Key)
				} else {
					entities[change.Key] = change.After
				}
			}
		}
		historical, err := multitable.FromEntities(entities)
		if err != nil {
			return result, nil, err
		}
		for _, id := range historical.AssetIDs() {
			pins[id] = true
		}
		row.Author = optional(author)
		row.Created = timestamp(row.Created)
		encoded, err := json.Marshal(row)
		if err != nil {
			return result, nil, err
		}
		remaining -= len(encoded)
		if remaining < 0 {
			return result, nil, fault.New(413, "backup_capacity", "备份清单超过大小限制")
		}
		result.History = append(result.History, row)
	}
	if err := rows.Err(); err != nil {
		return result, nil, err
	}
	current, err := backupEntities(state)
	if err != nil {
		return result, nil, err
	}
	if len(result.History) == 0 || !multitable.Equal(current, entities) {
		return result, nil, fault.New(422, "invalid_history", "表格历史与当前状态不一致")
	}
	ids := make([]string, 0, len(pins))
	for id := range pins {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return result, ids, nil
}

func backupEntities(state multitable.Snapshot) (map[string]json.RawMessage, error) {
	values, err := multitable.Entities(state)
	if err != nil {
		return nil, err
	}
	for key, raw := range values {
		name := "RecordSpec"
		if len(key) >= 6 && key[:6] == "table:" {
			name = "TableSpec"
		}
		value, err := multitable.NormalizeTransport(name, raw)
		if err != nil {
			return nil, err
		}
		values[key] = value
	}
	return values, nil
}
