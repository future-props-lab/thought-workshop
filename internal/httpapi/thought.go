package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/thought-workshop/internal/storage"
	"github.com/google/uuid"
)

type ModelSource interface {
	ModelOptions(context.Context, string) (protocol.ModelOptions, error)
}
type Thought struct {
	Store    *storage.Store
	Models   ModelSource
	Accounts AccountDirectory
	Staging  string
	Renderer *mediarender.Renderer
}

func handle(next func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := next(w, r); err != nil {
			fault.WriteProblem(w, r, err)
		}
	}
}
func principal(r *http.Request, writing bool) (apphost.Principal, error) {
	p, err := apphost.Current(r.Context())
	if err != nil {
		return p, err
	}
	if !slices.Contains(p.Actor.Scopes, "studio:private_read") || (writing && !slices.Contains(p.Actor.Scopes, "studio:write")) {
		return p, fault.New(403, "forbidden", "当前授权不能操作此内容")
	}
	return p, nil
}
func operation(r *http.Request) string {
	if value := r.Header.Get("X-FPL-Operation-ID"); value != "" {
		return value
	}
	return uuid.NewString()
}
func author(p apphost.Principal) storage.Author {
	name := p.Account.DisplayName
	if name == "" {
		name = p.Account.Username
	}
	return storage.Author{ID: p.Account.ID, Name: name}
}
func rawBody(w http.ResponseWriter, r *http.Request) (json.RawMessage, error) {
	return jsonio.Decode[json.RawMessage](w, r, 16<<20)
}
func integer(r *http.Request, name string, fallback int64) (int64, error) {
	if !r.URL.Query().Has(name) {
		return fallback, nil
	}
	value, err := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	if err != nil {
		return 0, fault.New(422, "validation_error", "分页或修订参数无效")
	}
	return value, nil
}
func boolean(r *http.Request, name string, fallback bool) (bool, error) {
	if !r.URL.Query().Has(name) {
		return fallback, nil
	}
	switch strings.ToLower(r.URL.Query().Get(name)) {
	case "true", "1", "yes", "on", "y", "t":
		return true, nil
	case "false", "0", "no", "off", "n", "f":
		return false, nil
	}
	return false, fault.New(422, "validation_error", "开关参数无效")
}
func pointer(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
func (a Thought) Install(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/thought-workshop/source-recovery", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, e := principal(r, false)
		if e != nil {
			return e
		}
		out, e := a.Store.SourceRecovery(r.Context(), p.OwnerID)
		if e != nil {
			return e
		}
		if e = p.Refresh(r.Context()); e != nil {
			return e
		}
		jsonio.Write(w, 200, out)
		return nil
	}))
	a.installKnowledge(mux)
	a.installNotes(mux)
	a.installUploads(mux)
	a.installLinkPreview(mux)
	a.installTables(mux)
	a.installKnowledgeTools(mux)
	a.installExportSnapshots(mux)
	a.installTemplates(mux)
	a.installCommunity(mux)
	a.installCommunityUploads(mux)
	a.installCommunityFiles(mux)
	a.installCommunityTables(mux)
	a.installBackup(mux)
	a.installImports(mux)
	a.installUnavailable(mux)
	mux.HandleFunc("GET /v1/thought-workshop/models", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		if a.Models == nil {
			return fault.New(503, "writing_models_unavailable", "写作模型暂不可用")
		}
		models, err := a.Models.ModelOptions(r.Context(), p.Token)
		if err != nil {
			return err
		}
		items := []map[string]string{}
		for _, model := range models.Models {
			if slices.Contains(model.Capabilities, "chat") {
				items = append(items, map[string]string{"id": model.ID, "label": model.Label})
			}
		}
		jsonio.Write(w, 200, items)
		return nil
	}))
}
