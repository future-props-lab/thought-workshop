package httpapi

import (
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/projecthttp"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/thought-workshop/internal/document"
)

func (a Thought) installKnowledge(mux *http.ServeMux) {
	const base = "/v1/thought-workshop/knowledge-bases"
	mux.HandleFunc("GET "+base, handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		trash, err := boolean(r, "trash", false)
		if err != nil {
			return err
		}
		result, err := a.Store.KnowledgeBases(r.Context(), p.OwnerID, r.URL.Query().Get("query"), trash)
		return projecthttp.WriteRead(w, r, p, result, err)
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
		body, err := document.ParseKnowledge(raw, false)
		if err != nil {
			return err
		}
		request, err := operations.ProjectRequestIDOrNew(r.Header)
		if err != nil {
			return err
		}
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.CreateKnowledge(r.Context(), p.OwnerID, request, body, author(p), p.Refresh)
		return projecthttp.WriteEdit(w, r, p, result, err)
	}))
	mux.HandleFunc("GET "+base+"/{project}", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		result, err := a.Store.GetKnowledge(r.Context(), p.OwnerID, r.PathValue("project"))
		return projecthttp.WriteRead(w, r, p, result, err)
	}))
	mux.HandleFunc("PUT "+base+"/{project}", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		raw, err := rawBody(w, r)
		if err != nil {
			return err
		}
		body, err := document.ParseKnowledge(raw, true)
		if err != nil {
			return err
		}
		request := operation(r)
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.PutKnowledge(r.Context(), p.OwnerID, r.PathValue("project"), request, body, p.Refresh)
		return projecthttp.WriteEdit(w, r, p, result, err)
	}))
	mux.HandleFunc("GET "+base+"/{project}/directory", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, false)
		if err != nil {
			return err
		}
		result, err := a.Store.Directory(r.Context(), p.OwnerID, r.PathValue("project"))
		return projecthttp.WriteRead(w, r, p, result, err)
	}))
	mux.HandleFunc("POST "+base+"/{project}/documents", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		raw, err := rawBody(w, r)
		if err != nil {
			return err
		}
		body, err := document.ParseDirectoryNote(raw, r.PathValue("project"))
		if err != nil {
			return err
		}
		request := operation(r)
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.CreateDocument(r.Context(), p.OwnerID, request, body, author(p), p.Refresh)
		return projecthttp.WriteEdit(w, r, p, result, err)
	}))
	mux.HandleFunc("POST "+base+"/{project}/move", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		raw, err := rawBody(w, r)
		if err != nil {
			return err
		}
		body, err := document.ParseMove(raw)
		if err != nil {
			return err
		}
		request := operation(r)
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.Move(r.Context(), p.OwnerID, r.PathValue("project"), request, body.Item, int64(body.Expected), body.Parent, body.Before, p.Refresh)
		return projecthttp.WriteEdit(w, r, p, result, err)
	}))
	mux.HandleFunc("DELETE "+base+"/{project}", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		expected, err := integer(r, "expected_revision", -1)
		if err != nil {
			return err
		}
		request := operation(r)
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.TransitionKnowledge(r.Context(), p.OwnerID, r.PathValue("project"), request, expected, false, p.Refresh)
		return projecthttp.WriteEdit(w, r, p, result, err)
	}))
	mux.HandleFunc("POST "+base+"/{project}/restore", handle(func(w http.ResponseWriter, r *http.Request) error {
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
		expected := int64(-1)
		if body.Expected != nil {
			expected = int64(*body.Expected)
		}
		request := operation(r)
		w.Header().Set("X-FPL-Operation-ID", request)
		result, err := a.Store.TransitionKnowledge(r.Context(), p.OwnerID, r.PathValue("project"), request, expected, true, p.Refresh)
		return projecthttp.WriteEdit(w, r, p, result, err)
	}))
}
