package main

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func ownedLifecycleJobs(ctx context.Context, files, rendering *sql.DB) ([]protocol.LifecycleBlocker, error) {
	out := []protocol.LifecycleBlocker{}
	// These database handles belong to this application's own initialized root.
	// The provider declares the tables; no sibling or Core schema is inspected.
	for _, check := range []struct {
		db                      *sql.DB
		table, column, terminal string
	}{
		{files, "asset_reference_intents", "state", "'committed','aborted'"},
		{files, "asset_thought_archive_batches", "state", "'published','aborted'"},
		{rendering, "galgame_export_jobs", "status", "'completed','succeeded','failed','cancelled'"},
		{rendering, "motion_render_jobs", "status", "'completed','succeeded','failed','cancelled'"},
		{rendering, "video_export_jobs", "status", "'completed','succeeded','failed','cancelled'"},
		{rendering, "video_media_jobs", "status", "'completed','succeeded','failed','cancelled'"},
	} {
		rows, err := check.db.QueryContext(ctx, "SELECT DISTINCT "+check.column+" FROM "+check.table+" WHERE "+check.column+" NOT IN ("+check.terminal+")")
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var state string
			if err := rows.Scan(&state); err != nil {
				rows.Close()
				return nil, err
			}
			out = append(out, protocol.LifecycleBlocker{Kind: check.table, Error: state})
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
