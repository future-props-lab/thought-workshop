package storage

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
)

func eraseNoteReceipts(ctx context.Context, tx *sql.Tx, current operations.Scope, knowledge string) error {
	for _, kind := range []string{"thought", "thought-note-create", "thought-document-create", "thought-note-save", "thought-note-transition", "thought-history-restore", "thought-template-apply", "thought-table-edit", "thought-table-csv", "thought-table-restore", "thought-community-note-save", "thought-community-table-edit", "thought-checkpoint-create", "thought-checkpoint-change"} {
		except := ""
		if kind == current.Kind {
			except = current.Request
		}
		if err := operations.EraseResource(ctx, tx, current.Owner, kind, current.Resource, except); err != nil {
			return err
		}
	}
	// A completed move contains a directory snapshot and document excerpts.
	// Keep its input binding, but do not serve that stale snapshot after purge.
	if err := operations.EraseResource(ctx, tx, current.Owner, "thought-directory-move", knowledge, ""); err != nil {
		return err
	}
	// Publication configuration receipts contain article titles. Erasing a
	// document also invalidates these cached configurations, without changing
	// the current permissions or another publication's stored facts.
	rows, err := tx.QueryContext(ctx, "SELECT id FROM thought_publications WHERE owner_user_id=? AND knowledge_base_id=?", current.Owner, knowledge)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		for _, kind := range []string{"thought-publication-save", "thought-publication-permissions"} {
			if err := operations.EraseResource(ctx, tx, current.Owner, kind, id, ""); err != nil {
				return err
			}
		}
	}
	return nil
}
