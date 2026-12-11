package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

type TableHistory struct {
	ID       string          `json:"id"`
	Revision int64           `json:"revision"`
	Author   *string         `json:"author_id"`
	Created  string          `json:"created_at"`
	Changes  json.RawMessage `json:"-"`
}

func (s *Store) TableHistory(ctx context.Context, owner, noteID string, offset int64) ([]TableHistory, error) {
	result := []TableHistory{}
	if offset < 0 {
		return result, fault.New(422, "validation_error", "历史分页参数无效")
	}
	if _, err := tableNote(ctx, s.db, owner, noteID); err != nil {
		return result, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,revision,author_id,CAST(created_at AS TEXT),changes FROM thought_data_changes WHERE note_id=? ORDER BY revision DESC LIMIT 30 OFFSET ?", noteID, offset)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var row TableHistory
		var author sql.NullString
		var raw string
		if err := rows.Scan(&row.ID, &row.Revision, &author, &row.Created, &raw); err != nil {
			return result, err
		}
		row.Author = optional(author)
		row.Created = timestamp(row.Created)
		row.Changes = json.RawMessage(raw)
		if !json.Valid(row.Changes) {
			return result, fault.New(500, "invalid_history", "表格历史数据无效")
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
func historicalTables(ctx context.Context, q tableQuery, noteID string, revision int64) (multitable.Snapshot, error) {
	var anchorRevision int64
	var raw string
	err := q.QueryRowContext(ctx, "SELECT revision,checkpoint FROM thought_data_changes WHERE note_id=? AND revision<=? AND checkpoint IS NOT NULL ORDER BY revision DESC LIMIT 1", noteID, revision).Scan(&anchorRevision, &raw)
	if err == sql.ErrNoRows {
		return multitable.Snapshot{}, fault.New(404, "not_found", "表格历史不存在")
	}
	if err != nil {
		return multitable.Snapshot{}, err
	}
	state, err := multitable.DecodeSnapshot([]byte(raw))
	if err != nil {
		return state, err
	}
	entities, err := multitable.Entities(state)
	if err != nil {
		return state, err
	}
	rows, err := q.QueryContext(ctx, "SELECT changes FROM thought_data_changes WHERE note_id=? AND revision>? AND revision<=? ORDER BY revision", noteID, anchorRevision, revision)
	if err != nil {
		return state, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return state, err
		}
		var changes []multitable.Change
		if err := json.Unmarshal([]byte(raw), &changes); err != nil {
			return state, err
		}
		for _, change := range changes {
			if len(change.After) == 0 || bytes.Equal(bytes.TrimSpace(change.After), []byte("null")) {
				delete(entities, change.Key)
			} else {
				entities[change.Key] = change.After
			}
		}
	}
	if err := rows.Err(); err != nil {
		return state, err
	}
	return multitable.FromEntities(entities)
}
func (s *Store) TableHistorical(ctx context.Context, owner, noteID string, revision int64) (multitable.Snapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return multitable.Snapshot{}, err
	}
	defer tx.Rollback()
	note, err := tableNote(ctx, tx, owner, noteID)
	if err != nil {
		return multitable.Snapshot{}, err
	}
	if revision < 0 || revision > note.Revision {
		return multitable.Snapshot{}, fault.New(404, "not_found", "表格历史不存在")
	}
	result, err := historicalTables(ctx, tx, noteID, revision)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
func (s *Store) RestoreTables(ctx context.Context, owner, noteID, request string, revision, expected int64, author Author, lookup Members) (multitable.BatchOut, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return multitable.BatchOut{}, err
	}
	defer unlock()
	hash, err := fingerprint(map[string]any{"revision": revision, "expected_revision": expected})
	if err != nil {
		return multitable.BatchOut{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-table-restore", Resource: noteID, Request: request, Fingerprint: hash}
	if saved, found, err := replay[multitable.BatchOut](ctx, s.db, scope); found || err != nil {
		return saved, err
	}
	note, err := tableNote(ctx, s.db, owner, noteID)
	if err != nil {
		return multitable.BatchOut{}, err
	}
	if note.Revision != expected {
		return multitable.BatchOut{}, tableConflict(ctx, s.db, note, expected)
	}
	if revision < 0 || revision > note.Revision {
		return multitable.BatchOut{}, fault.New(404, "not_found", "表格历史不存在")
	}
	before, err := tableSnapshot(ctx, s.db, noteID)
	if err != nil {
		return multitable.BatchOut{}, err
	}
	after, err := historicalTables(ctx, s.db, noteID, revision)
	if err != nil {
		return multitable.BatchOut{}, err
	}
	return s.commitTables(ctx, scope, note, before, after, nil, author, lookup, true)
}
