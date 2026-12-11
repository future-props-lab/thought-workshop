package httpapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
)

type noContent struct{}

func knowledgeRoute(writing bool, next func(context.Context, apphost.Principal, string, *http.Request, http.ResponseWriter) (any, error)) http.HandlerFunc {
	return handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, writing)
		if err != nil {
			return err
		}
		request := ""
		if writing {
			request = operation(r)
			w.Header().Set("X-FPL-Operation-ID", request)
		}
		value, err := next(r.Context(), p, request, r, w)
		if err != nil {
			return err
		}
		if _, empty := value.(noContent); empty {
			w.WriteHeader(204)
		} else {
			jsonio.Write(w, 200, value)
		}
		return nil
	})
}
func (a Thought) installKnowledgeTools(mux *http.ServeMux) {
	const base = "/v1/thought-workshop"
	mux.HandleFunc("GET "+base+"/notes/{note}/copy-snapshot", knowledgeRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		subtree, err := boolean(r, "subtree", false)
		if err != nil {
			return nil, err
		}
		return a.Store.CopySnapshot(ctx, p.OwnerID, r.PathValue("note"), subtree)
	}))
	mux.HandleFunc("POST "+base+"/notes/{note}/duplicate", knowledgeRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		body, err := knowledgetools.DecodeDuplicate(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.Duplicate(ctx, p.OwnerID, r.PathValue("note"), request, body, author(p))
	}))
	mux.HandleFunc("GET "+base+"/search", knowledgeRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		favorite, err := boolean(r, "favorite", false)
		if err != nil {
			return nil, err
		}
		titleOnly, err := boolean(r, "title_only", false)
		if err != nil {
			return nil, err
		}
		offset, err := integer(r, "offset", 0)
		if err != nil {
			return nil, err
		}
		limit, err := integer(r, "limit", 40)
		if err != nil {
			return nil, err
		}
		query := r.URL.Query()
		raw, _ := json.Marshal(map[string]any{"query": query.Get("query"), "knowledge_base_id": pointer(query.Get("knowledge_base_id")), "tag": query.Get("tag"), "favorite": favorite, "title_only": titleOnly})
		criteria, err := knowledgetools.DecodeCriteria(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.Search(ctx, p.OwnerID, criteria, int(offset), int(limit))
	}))
	mux.HandleFunc("POST "+base+"/references/resolve", knowledgeRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		ids, err := knowledgetools.DecodeResolve(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.ResolveReferences(ctx, p.OwnerID, ids)
	}))
	mux.HandleFunc("GET "+base+"/notes/{note}/backlinks", knowledgeRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		offset, err := integer(r, "offset", 0)
		if err != nil {
			return nil, err
		}
		limit, err := integer(r, "limit", 40)
		if err != nil {
			return nil, err
		}
		return a.Store.Backlinks(ctx, p.OwnerID, r.PathValue("note"), int(offset), int(limit))
	}))
	mux.HandleFunc("GET "+base+"/notes/{note}/checkpoints", knowledgeRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		return a.Store.Checkpoints(ctx, p.OwnerID, r.PathValue("note"))
	}))
	mux.HandleFunc("POST "+base+"/notes/{note}/checkpoints", knowledgeRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		body, err := knowledgetools.DecodeCheckpoint(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.CreateCheckpoint(ctx, p.OwnerID, r.PathValue("note"), request, body)
	}))
	mux.HandleFunc("PUT "+base+"/notes/{note}/checkpoints/{checkpoint}", knowledgeRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		body, err := knowledgetools.DecodeCheckpointRename(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.ChangeCheckpoint(ctx, p.OwnerID, r.PathValue("note"), r.PathValue("checkpoint"), request, int64(body.Expected), &body.Name)
	}))
	mux.HandleFunc("DELETE "+base+"/notes/{note}/checkpoints/{checkpoint}", knowledgeRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		expected, err := integer(r, "expected_revision", -1)
		if err != nil {
			return nil, err
		}
		if expected < 0 {
			return nil, fault.New(422, "validation_error", "需要快照标记版本")
		}
		_, err = a.Store.ChangeCheckpoint(ctx, p.OwnerID, r.PathValue("note"), r.PathValue("checkpoint"), request, expected, nil)
		return noContent{}, err
	}))
	mux.HandleFunc("GET "+base+"/preferences/filters", knowledgeRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		return a.Store.Filters(ctx, p.OwnerID, p.Account.ID)
	}))
	mux.HandleFunc("POST "+base+"/preferences/filters", knowledgeRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		body, err := knowledgetools.DecodeFilter(raw, false)
		if err != nil {
			return nil, err
		}
		return a.Store.SaveFilter(ctx, p.OwnerID, p.Account.ID, "", request, body)
	}))
	mux.HandleFunc("PUT "+base+"/preferences/filters/{filter}", knowledgeRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		body, err := knowledgetools.DecodeFilter(raw, true)
		if err != nil {
			return nil, err
		}
		return a.Store.SaveFilter(ctx, p.OwnerID, p.Account.ID, r.PathValue("filter"), request, body)
	}))
	mux.HandleFunc("DELETE "+base+"/preferences/filters/{filter}", knowledgeRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		expected, err := integer(r, "expected_revision", -1)
		if err != nil {
			return nil, err
		}
		if expected < 0 {
			return nil, fault.New(422, "validation_error", "需要筛选版本")
		}
		err = a.Store.DeleteFilter(ctx, p.OwnerID, p.Account.ID, r.PathValue("filter"), request, expected)
		return noContent{}, err
	}))
	mux.HandleFunc("GET "+base+"/preferences/recent", knowledgeRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		return a.Store.RecentReading(ctx, p.OwnerID, p.Account.ID)
	}))
	mux.HandleFunc("GET "+base+"/preferences/reading", knowledgeRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		resource := r.URL.Query().Get("resource_id")
		raw, _ := json.Marshal(map[string]any{"resource_id": resource, "title": "lookup"})
		if _, err := knowledgetools.DecodeReading(raw); err != nil {
			return nil, err
		}
		return a.Store.Reading(ctx, p.OwnerID, p.Account.ID, resource)
	}))
	mux.HandleFunc("POST "+base+"/preferences/reading", knowledgeRoute(true, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		body, err := knowledgetools.DecodeReading(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.RecordReading(ctx, p.OwnerID, p.Account.ID, body)
	}))
}
