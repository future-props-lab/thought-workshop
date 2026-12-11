package httpapi

import (
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/storage"
	"net/http"
)

func (a Thought) installNotes(mux *http.ServeMux) {
	const base = "/v1/thought-workshop/notes"
	mux.HandleFunc("GET "+base, handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		if !r.URL.Query().Has("knowledge_base_id") {
			return fault.New(422, "validation_error", "需要知识库标识")
		}
		offset, err := integer(r, "offset", 0)
		if err != nil {
			return err
		}
		limit, err := integer(r, "limit", 40)
		if err != nil {
			return err
		}
		q := r.URL.Query()
		result, err := a.Store.Notes(r.Context(), p.OwnerID, storage.NoteQuery{KnowledgeID: q.Get("knowledge_base_id"), Query: q.Get("query"), ParentID: q.Get("parent_id"), Tag: q.Get("tag"), View: q.Get("view"), Sort: q.Get("sort"), Offset: int(offset), Limit: int(limit)})
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("POST "+base, handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		raw, err := rawBody(w, r)
		if err != nil {
			return err
		}
		body, err := document.ParseNote("ThoughtNoteCreate", raw)
		if err != nil {
			return err
		}
		request := operation(r)
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.CreateNote(r.Context(), p.OwnerID, request, body, author(p))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("GET "+base+"/{note}", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		result, err := a.Store.GetNote(r.Context(), p.OwnerID, r.PathValue("note"))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("PUT "+base+"/{note}", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		raw, err := rawBody(w, r)
		if err != nil {
			return err
		}
		body, err := document.ParseNote("ThoughtNotePut", raw)
		if err != nil {
			return err
		}
		request := operation(r)
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.PutNote(r.Context(), p.OwnerID, r.PathValue("note"), request, body, author(p))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("POST "+base+"/{note}/operations", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		raw, err := rawBody(w, r)
		if err != nil {
			return err
		}
		batch, err := document.ParseBatch(raw)
		if err != nil {
			return err
		}
		w.Header().Set("X-FPL-Operation-ID", batch.Request)
		result, err := a.Store.EditNote(r.Context(), p.OwnerID, r.PathValue("note"), batch, author(p))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("GET "+base+"/{note}/history", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		limit, err := integer(r, "limit", 30)
		if err != nil {
			return err
		}
		result, err := a.Store.History(r.Context(), p.OwnerID, r.PathValue("note"), pointer(r.URL.Query().Get("cursor")), int(limit))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("GET "+base+"/{note}/history/{history}", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		result, err := a.Store.HistoryDetail(r.Context(), p.OwnerID, r.PathValue("note"), r.PathValue("history"))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("POST "+base+"/{note}/history/{history}/restore", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		body, err := jsonio.Decode[struct {
			Expected *jsonio.Integer64 `json:"expected_revision"`
		}](w, r, 16384)
		if err != nil {
			return err
		}
		if body.Expected == nil || *body.Expected < 0 {
			return fault.New(422, "validation_error", "需要笔记修订版本")
		}
		request := operation(r)
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.RestoreHistory(r.Context(), p.OwnerID, r.PathValue("note"), r.PathValue("history"), request, int64(*body.Expected), author(p))
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("DELETE "+base+"/{note}", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		expected, err := integer(r, "expected_revision", -1)
		if err != nil {
			return err
		}
		knowledge, err := integer(r, "expected_knowledge_revision", -1)
		if err != nil {
			return err
		}
		permanent, err := boolean(r, "permanent", false)
		if err != nil {
			return err
		}
		cascade, err := boolean(r, "cascade_children", false)
		if err != nil {
			return err
		}
		action := "trash"
		if permanent {
			action = "purge"
		}
		request := operation(r)
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.TransitionNote(r.Context(), p.OwnerID, r.PathValue("note"), request, expected, knowledge, action, cascade)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
	mux.HandleFunc("POST "+base+"/{note}/restore", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		body, err := jsonio.Decode[struct {
			Expected  *jsonio.Integer64 `json:"expected_revision"`
			Knowledge *jsonio.Integer64 `json:"expected_knowledge_revision"`
		}](w, r, 16384)
		if err != nil {
			return err
		}
		if body.Expected == nil || body.Knowledge == nil {
			return fault.New(422, "validation_error", "需要笔记与知识库修订版本")
		}
		request := operation(r)
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.TransitionNote(r.Context(), p.OwnerID, r.PathValue("note"), request, int64(*body.Expected), int64(*body.Knowledge), "restore", false)
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
}
