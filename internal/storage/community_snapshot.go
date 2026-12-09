package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
)

// CommunitySnapshot is the reader-visible article collection exported from one
// publication. Documents keep their current content; read history is absent.
type CommunitySnapshot struct {
	KnowledgeBase Publication       `json:"knowledge_base"`
	Documents     []json.RawMessage `json:"documents"`
	AssetIDs      []string          `json:"asset_ids"`
}

func (s *Store) CommunitySnapshot(ctx context.Context, access CommunityAccess, id string) (CommunitySnapshot, error) {
	result := CommunitySnapshot{Documents: []json.RawMessage{}, AssetIDs: []string{}}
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
	rows, err := visibleArticles(ctx, tx, pub, access.Actor, "")
	if err != nil {
		return result, err
	}
	if len(rows) == 0 && !access.Actor.Owns(pub.Owner) {
		return result, communityMissing()
	}
	result.KnowledgeBase, err = publicationOutput(ctx, tx, access, pub, rows)
	if err != nil {
		return result, err
	}
	visible := map[string]bool{}
	for _, row := range rows {
		visible[row.Note.ID] = true
	}
	assets := map[string]bool{}
	for _, row := range rows {
		note := row.Note
		if note.ParentID != nil && !visible[*note.ParentID] {
			note.ParentID = nil
		}
		raw, err := snapshotNote(note, "note")
		if err != nil {
			return result, err
		}
		result.Documents = append(result.Documents, raw)
		ids, err := articleFileIDs(ctx, tx, row)
		if err != nil {
			return result, err
		}
		for _, asset := range ids {
			assets[asset] = true
		}
	}
	for asset := range assets {
		result.AssetIDs = append(result.AssetIDs, asset)
	}
	slices.Sort(result.AssetIDs)
	return result, tx.Commit()
}
