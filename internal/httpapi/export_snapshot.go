package httpapi

import (
	"context"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

// installExportSnapshots exposes the two read-only snapshots the export action
// downloads: the owner's knowledge base and one reader-visible community
// publication. Both return documents and the asset ids they reference.
func (a Thought) installExportSnapshots(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/thought-workshop/knowledge-bases/{project}/export-snapshot", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		result, err := a.Store.LibraryExportSnapshot(r.Context(), p.OwnerID, r.PathValue("project"))
		if err != nil {
			return err
		}
		if err := p.Refresh(r.Context()); err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("GET /v1/thought-workshop/community/publications/{publication}/export-snapshot", communityRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		return a.Store.CommunitySnapshot(ctx, a.communityAccess(p), r.PathValue("publication"))
	}))
}
