package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
)

// LibraryExportSnapshot is the read-only knowledge base view used by the
// explicit export action. It never widens access beyond the owner's library.
type LibraryExportSnapshot struct {
	KnowledgeBase KnowledgeBase     `json:"knowledge_base"`
	Documents     []json.RawMessage `json:"documents"`
	AssetIDs      []string          `json:"asset_ids"`
}

func (s *Store) LibraryExportSnapshot(ctx context.Context, owner, id string) (LibraryExportSnapshot, error) {
	result := LibraryExportSnapshot{Documents: []json.RawMessage{}, AssetIDs: []string{}}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	result.KnowledgeBase, err = loadKnowledge(ctx, tx, owner, id, false)
	if err != nil {
		return result, err
	}
	assets := map[string]bool{}
	if result.KnowledgeBase.CoverID != nil {
		assets[*result.KnowledgeBase.CoverID] = true
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM thought_notes WHERE owner_user_id=? AND knowledge_base_id=? AND deleted_at IS NULL ORDER BY position,id`, owner, id)
	if err != nil {
		return result, err
	}
	ids := []string{}
	for rows.Next() {
		var note string
		if err := rows.Scan(&note); err != nil {
			rows.Close()
			return result, err
		}
		ids = append(ids, note)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return result, err
	}
	for _, noteID := range ids {
		note, doc, err := loadNote(ctx, tx, owner, noteID)
		if err != nil {
			return result, err
		}
		for _, asset := range fileIDs(doc) {
			assets[asset] = true
		}
		raw, err := snapshotNote(note, "note")
		if err != nil {
			return result, err
		}
		result.Documents = append(result.Documents, raw)
	}
	for asset := range assets {
		result.AssetIDs = append(result.AssetIDs, asset)
	}
	slices.Sort(result.AssetIDs)
	return result, tx.Commit()
}

// snapshotNote serializes the stored note as the portable document record.
func snapshotNote(note Note, kind string) (json.RawMessage, error) {
	raw, err := json.Marshal(note)
	if err != nil {
		return nil, err
	}
	var value map[string]json.RawMessage
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(kind)
	if err != nil {
		return nil, err
	}
	value["kind"] = encoded
	return json.Marshal(value)
}
