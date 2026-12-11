package httpapi

import (
	"context"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
)

func (a Thought) installTemplates(mux *http.ServeMux) {
	const base = "/v1/thought-workshop/templates"
	mux.HandleFunc("GET "+base, knowledgeRoute(false, func(ctx context.Context, p apphost.Principal, _ string, r *http.Request, w http.ResponseWriter) (any, error) {
		return a.Store.Templates(ctx, p.OwnerID)
	}))
	mux.HandleFunc("POST "+base, knowledgeRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		body, err := knowledgetools.DecodeTemplate(raw, false)
		if err != nil {
			return nil, err
		}
		return a.Store.SaveTemplate(ctx, p.OwnerID, "", request, body)
	}))
	mux.HandleFunc("PUT "+base+"/{template}", knowledgeRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		body, err := knowledgetools.DecodeTemplate(raw, true)
		if err != nil {
			return nil, err
		}
		return a.Store.SaveTemplate(ctx, p.OwnerID, r.PathValue("template"), request, body)
	}))
	mux.HandleFunc("DELETE "+base+"/{template}", knowledgeRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		expected, err := integer(r, "expected_revision", -1)
		if err != nil {
			return nil, err
		}
		if expected < 0 {
			return nil, fault.New(422, "validation_error", "需要模板修订版本")
		}
		err = a.Store.DeleteTemplate(ctx, p.OwnerID, r.PathValue("template"), request, expected)
		return noContent{}, err
	}))
	mux.HandleFunc("POST "+base+"/{template}/apply", knowledgeRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		raw, err := rawBody(w, r)
		if err != nil {
			return nil, err
		}
		body, err := knowledgetools.DecodeTemplateApply(raw)
		if err != nil {
			return nil, err
		}
		return a.Store.ApplyTemplate(ctx, p.OwnerID, r.PathValue("template"), request, body, author(p))
	}))
}
