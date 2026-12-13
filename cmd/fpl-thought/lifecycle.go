package main

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/stopcheck"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

func ownedLifecycleJobs(ctx context.Context, files, rendering *sql.DB) ([]protocol.LifecycleBlocker, error) {
	return stopcheck.Ledgers(ctx, []stopcheck.Ledger{
		{DB: files, Table: "asset_reference_intents", Column: "state", Terminal: []string{"committed", "aborted"}},
		{DB: files, Table: "asset_thought_archive_batches", Column: "state", Terminal: []string{"published", "aborted"}},
		{DB: rendering, Table: "galgame_export_jobs", Column: "status", Terminal: []string{"completed", "succeeded", "failed", "cancelled"}},
		{DB: rendering, Table: "motion_render_jobs", Column: "status", Terminal: []string{"completed", "succeeded", "failed", "cancelled"}},
		{DB: rendering, Table: "video_export_jobs", Column: "status", Terminal: []string{"completed", "succeeded", "failed", "cancelled"}},
		{DB: rendering, Table: "video_media_jobs", Column: "status", Terminal: []string{"completed", "succeeded", "failed", "cancelled"}},
	})
}
