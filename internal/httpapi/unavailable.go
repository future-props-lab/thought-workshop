package httpapi

import (
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

// installUnavailable registers endpoints the Go service has not ported yet.
// They answer 503 with a stable code so the editor can explain the gap instead
// of treating the action as missing content.
func (a Thought) installUnavailable(mux *http.ServeMux) {
	externalSync := func(w http.ResponseWriter, r *http.Request) error {
		if _, err := principal(r, r.Method != http.MethodGet); err != nil {
			return err
		}
		return fault.New(503, "external_sync_unavailable", "外部同步暂不可用")
	}
	const notes = "/v1/thought-workshop/notes/{note}/external-sync"
	mux.HandleFunc("GET "+notes, handle(externalSync))
	mux.HandleFunc("PUT "+notes+"/binding", handle(externalSync))
	mux.HandleFunc("DELETE "+notes+"/binding", handle(externalSync))
	mux.HandleFunc("POST "+notes+"/preview", handle(externalSync))
	mux.HandleFunc("POST "+notes+"/tasks", handle(externalSync))
	mux.HandleFunc("GET "+notes+"/tasks/{task}", handle(externalSync))
	mux.HandleFunc("POST "+notes+"/tasks/{task}/reconcile", handle(externalSync))

	officialImport := func(w http.ResponseWriter, r *http.Request) error {
		if _, err := principal(r, r.Method != http.MethodGet); err != nil {
			return err
		}
		return fault.New(503, "official_import_unavailable", "官方内容导入暂不可用")
	}
	const community = "/v1/thought-workshop/community"
	mux.HandleFunc("GET "+community+"/official-import/preview", handle(officialImport))
	mux.HandleFunc("GET "+community+"/official-import/{request}", handle(officialImport))
	mux.HandleFunc("POST "+community+"/official-import", handle(officialImport))
	mux.HandleFunc("GET "+community+"/official-links/{library}", handle(officialImport))
}
