package httpapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

func (a Thought) installCommunityTables(mux *http.ServeMux) {
	const base = "/v1/thought-workshop/community/publications/{publication}/notes/{note}/multitable"
	mux.HandleFunc("GET "+base, communityRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		return a.Store.CommunityTableStructure(ctx, a.communityAccess(p), r.PathValue("publication"), r.PathValue("note"), r.URL.Query().Get("parent_note_id"))
	}))
	mux.HandleFunc("POST "+base+"/tables/{table}/query", communityRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		query, err := multitable.DecodeQuery(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.CommunityTableRecords(ctx, a.communityAccess(p), r.PathValue("publication"), r.PathValue("note"), r.PathValue("table"), r.URL.Query().Get("parent_note_id"), query)
	}))
	mux.HandleFunc("POST "+base+"/conversion-preview", communityRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		raw, err = multitable.NormalizeTransport("ConversionIn", raw)
		if err != nil {
			return nil, err
		}
		var body struct {
			Table json.RawMessage `json:"table"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, err
		}
		table, err := multitable.DecodeTable(body.Table)
		if err != nil {
			return nil, err
		}
		return a.Store.CommunityTableConversion(ctx, a.communityAccess(p), r.PathValue("publication"), r.PathValue("note"), r.URL.Query().Get("parent_note_id"), table)
	}))
	mux.HandleFunc("POST "+base+"/operations", communityRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		batch, err := multitable.DecodeBatch(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.ApplyCommunityTables(ctx, a.communityAccess(p), r.PathValue("publication"), r.PathValue("note"), r.URL.Query().Get("parent_note_id"), request, batch, author(p))
	}))
}
