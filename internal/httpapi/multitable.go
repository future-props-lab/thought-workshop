package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
	"github.com/future-props-lab/thought-workshop/internal/storage"
)

type AccountDirectory interface {
	Directory(context.Context, string, []string, []string) (client.Directory, error)
}

func (a Thought) members(p apphost.Principal) storage.Members {
	return func(ctx context.Context, ids []string) (map[string]string, error) {
		if a.Accounts == nil {
			return nil, fault.New(503, "account_directory_unavailable", "账号目录尚未连接")
		}
		rows, err := a.Accounts.Directory(ctx, p.Account.ID, ids, nil)
		if err != nil {
			return nil, err
		}
		if err := p.Refresh(ctx); err != nil {
			return nil, err
		}
		result := map[string]string{}
		for _, row := range rows.Profiles {
			if row.Active && slices.Contains(ids, row.ID) {
				name := textutil.Trim(row.DisplayName)
				if name == "" {
					name = row.Username
				}
				result[row.ID] = name
			}
		}
		return result, nil
	}
}
func tableRevision(r *http.Request) (int64, error) {
	value, err := strconv.ParseInt(r.PathValue("revision"), 10, 64)
	if err != nil {
		return 0, fault.New(422, "validation_error", "表格历史版本无效")
	}
	return value, nil
}
func (a Thought) installTables(mux *http.ServeMux) {
	const base = "/v1/thought-workshop/notes/{note}/multitable"
	mux.HandleFunc("POST "+base+"/csv-preview", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		if _, err := a.Store.TableStructure(r.Context(), p.OwnerID, r.PathValue("note")); err != nil {
			return err
		}
		raw, err := rawBody(w, r)
		if err != nil {
			return err
		}
		body, err := multitable.DecodeCSVSource(raw)
		if err != nil {
			return err
		}
		result, err := multitable.PreviewCSV(body)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("POST "+base+"/tables/{table}/csv-import", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		raw, err := rawBody(w, r)
		if err != nil {
			return err
		}
		body, err := multitable.DecodeCSVInput(raw)
		if err != nil {
			return err
		}
		request := operation(r)
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.ImportTableCSV(r.Context(), p.OwnerID, r.PathValue("note"), r.PathValue("table"), request, body, author(p), a.members(p))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("POST "+base+"/tables/{table}/csv-export", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		raw, err := rawBody(w, r)
		if err != nil {
			return err
		}
		body, err := multitable.DecodeQuery(raw)
		if err != nil {
			return err
		}
		result, err := a.Store.ExportTableCSV(r.Context(), p.OwnerID, r.PathValue("note"), r.PathValue("table"), body)
		if err != nil {
			return err
		}
		if err := p.Refresh(r.Context()); err != nil {
			return err
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="table.csv"`)
		w.WriteHeader(200)
		_, err = w.Write(result)
		return err
	}))
	mux.HandleFunc("GET "+base, handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		result, err := a.Store.TableStructure(r.Context(), p.OwnerID, r.PathValue("note"))
		if err != nil {
			return err
		}
		if !slices.Contains(p.Actor.Scopes, "studio:write") {
			result.Role = "read"
			result.CanEdit = false
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("POST "+base+"/tables/{table}/query", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		raw, err := rawBody(w, r)
		if err != nil {
			return err
		}
		body, err := multitable.DecodeQuery(raw)
		if err != nil {
			return err
		}
		result, err := a.Store.TableRecords(r.Context(), p.OwnerID, r.PathValue("note"), r.PathValue("table"), body, a.members(p))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("POST "+base+"/operations", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		raw, err := rawBody(w, r)
		if err != nil {
			return err
		}
		body, err := multitable.DecodeBatch(raw)
		if err != nil {
			return err
		}
		request := operation(r)
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.ApplyTables(r.Context(), p.OwnerID, r.PathValue("note"), request, body, author(p), a.members(p))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("POST "+base+"/conversion-preview", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		raw, err := rawBody(w, r)
		if err != nil {
			return err
		}
		raw, err = multitable.NormalizeTransport("ConversionIn", raw)
		if err != nil {
			return err
		}
		var body struct {
			Table json.RawMessage `json:"table"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return err
		}
		table, err := multitable.DecodeTable(body.Table)
		if err != nil {
			return err
		}
		result, err := a.Store.TableConversion(r.Context(), p.OwnerID, r.PathValue("note"), table)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("GET "+base+"/history", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		offset, err := integer(r, "offset", 0)
		if err != nil {
			return err
		}
		result, err := a.Store.TableHistory(r.Context(), p.OwnerID, r.PathValue("note"), offset)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("GET "+base+"/history/{revision}", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		revision, err := tableRevision(r)
		if err != nil {
			return err
		}
		result, err := a.Store.TableHistorical(r.Context(), p.OwnerID, r.PathValue("note"), revision)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("POST "+base+"/history/{revision}/restore", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		revision, err := tableRevision(r)
		if err != nil {
			return err
		}
		raw, err := rawBody(w, r)
		if err != nil {
			return err
		}
		raw, err = multitable.NormalizeTransport("RestoreIn", raw)
		if err != nil {
			return err
		}
		var body struct {
			Expected jsonio.Integer64 `json:"expected_revision"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return err
		}
		request := operation(r)
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.RestoreTables(r.Context(), p.OwnerID, r.PathValue("note"), request, revision, int64(body.Expected), author(p), a.members(p))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
}
