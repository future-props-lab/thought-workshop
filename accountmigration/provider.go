// Package accountmigration registers the application's stopped storage adapter.
package accountmigration

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/accountmerge"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/thought-workshop/internal/schema"
)

func Provider() accountmerge.Provider {
	return accountmerge.Provider{App: "dsh-thought-workshop", Service: "thought", Projects: "thought_knowledge_bases", Port: 9363, Open: schema.Open, UpgradeBusiness: schema.Upgrade, PrepareTransfer: revokePublicationAccess}
}

// revokePublicationAccess retains historical publication rows for attribution.
// Moving a document never grants its new owner a live publication or share.
func revokePublicationAccess(ctx context.Context, root, source, target string) error {
	db, err := schema.Open(ctx, root, "thought")
	if err != nil {
		return err
	}
	defer db.Close()
	return sqlite.Transaction(ctx, db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE thought_publications SET active=0,read_only=1,editable_platform_roles='[]',revision=revision+1 WHERE owner_user_id=?", source)
		return err
	})
}
