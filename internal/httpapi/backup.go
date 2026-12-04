package httpapi

import "net/http"

func (a Thought) installBackup(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/thought-workshop/backup", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		backup, err := a.Store.ExportBackup(r.Context(), p.OwnerID, r.URL.Query().Get("knowledge_base_id"), a.Staging)
		if err != nil {
			return err
		}
		defer backup.Close()
		if err := p.Refresh(r.Context()); err != nil {
			return err
		}
		info, err := backup.File.Stat()
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="thought-workshop.zip"`)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "thought-workshop.zip", info.ModTime(), backup.File)
		return nil
	}))
}
