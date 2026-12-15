// Package accountmigration registers the application's stopped storage adapter.
package accountmigration

import (
	"github.com/future-props-lab/fpl-core/packages/go/accountmerge"
	"github.com/future-props-lab/thought-workshop/internal/schema"
)

func Provider() accountmerge.Provider {
	return accountmerge.Provider{App: "dsh-thought-workshop", Service: "thought", Projects: "thought_knowledge_bases", Port: 9363, Open: schema.Open, Restricted: []string{"thought_sync_bindings", "thought_publications"}}
}
