package httpapi

import (
	"context"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

type FileBrowser struct {
	Store interface {
		FileProjects(context.Context, string) ([]protocol.FileProjectSummary, error)
		FileProjectReferences(context.Context, string, string) ([]string, error)
	}
}

func (f FileBrowser) Install(mux *http.ServeMux) {
	(apphost.ProjectFileBrowser{Projects: f.Store.FileProjects, References: f.Store.FileProjectReferences}).Install(mux)
}
