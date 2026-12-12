package storage

import (
	"context"
	"database/sql"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

// FileProjects is the owner-scoped projection; Core never infers application tables.
func (s *Store) FileProjects(ctx context.Context, owner string) ([]protocol.FileProjectSummary, error) {
	return assets.ScanFileProjects(s.db.QueryContext(ctx, "SELECT id,title FROM thought_knowledge_bases WHERE owner_user_id=? AND deleted_at IS NULL ORDER BY updated_at DESC,id", owner))
}

// FileProjectReferences projects the current private library, including its
// cover and home. Publication grants, draft uploads and retention pins are
// separate from the owner's current document contents.
func (s *Store) FileProjectReferences(ctx context.Context, owner, id string) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	base, err := loadKnowledge(ctx, tx, owner, id, false)
	if err != nil {
		return nil, err
	}
	found := map[string]bool{}
	ids, err := s.cover(ctx, owner, base.CoverID)
	if err != nil {
		return nil, err
	}
	tables, err := currentDocumentFiles(ctx, tx, owner, id, found)
	if err != nil {
		return nil, err
	}
	// thought_data_assets also pins historical attachments. Read the current
	// cells instead, after closing the note cursor on this same transaction.
	for _, note := range tables {
		state, err := tableSnapshot(ctx, tx, note)
		if err != nil {
			return nil, err
		}
		if err := multitable.Validate(&state); err != nil {
			return nil, err
		}
		for _, asset := range state.AssetIDs() {
			found[asset] = true
		}
	}
	for asset := range found {
		if base.CoverID != nil && asset == *base.CoverID {
			continue
		}
		// An imported identifier alone is never authority to expose a file.
		if _, err := s.libraryAsset(ctx, owner, asset); err != nil {
			return nil, err
		}
		ids = append(ids, asset)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	slices.Sort(ids)
	return ids, nil
}

func currentDocumentFiles(ctx context.Context, tx *sql.Tx, owner, id string, found map[string]bool) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,kind,document FROM thought_notes
 WHERE owner_user_id=? AND knowledge_base_id=? AND deleted_at IS NULL`, owner, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var note, kind string
		var raw []byte
		if err := rows.Scan(&note, &kind, &raw); err != nil {
			return nil, err
		}
		doc, err := document.ReadStored(raw)
		if err != nil {
			return nil, err
		}
		// Check the document envelope without revalidating opaque historical
		// nodes against the editing schema or rewriting stored content.
		if _, ok := doc.Value["content"].([]any); !ok || doc.Value["type"] != "doc" {
			return nil, fault.New(422, "thought_error", "笔记正文根节点无效")
		}
		for _, asset := range fileIDs(doc) {
			found[asset] = true
		}
		if kind == "multitable" {
			tables = append(tables, note)
		}
	}
	return tables, rows.Err()
}
