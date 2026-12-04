package httpapi

import (
	"mime"
	"net/http"
	"slices"
	"time"

	"github.com/future-props-lab/fpl-core/apphost"
	"github.com/future-props-lab/fpl-kit/fault"
)

func (a Thought) communityFile(w http.ResponseWriter, r *http.Request, cover bool) error {
	p, err := apphost.Current(r.Context())
	if err != nil {
		return err
	}
	if p.Actor.AuthKind != "session" || !slices.Contains(p.Actor.Scopes, "studio:read") {
		return fault.New(404, "not_found", "内容不存在或不可访问")
	}
	// Thumbnail decoding will use the provider's bounded media component. The
	// original is never returned disguised as a requested thumbnail.
	if r.URL.Query().Has("size") {
		return fault.New(422, "thumbnail_unsupported", "此素材暂不支持缩略预览")
	}
	file, asset, err := a.Store.OpenCommunityFile(r.Context(), a.communityAccess(p), r.PathValue("publication"), r.PathValue("asset"), r.URL.Query().Get("note_id"), cover)
	if err != nil {
		return err
	}
	defer file.Close()
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", asset.MIMEType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": asset.OriginalFilename}))
	if asset.MIMEType == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	http.ServeContent(w, r, asset.OriginalFilename, time.Time{}, file)
	return nil
}
func (a Thought) installCommunityFiles(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/thought-workshop/community/publications/{publication}/cover", handle(func(w http.ResponseWriter, r *http.Request) error { return a.communityFile(w, r, true) }))
	mux.HandleFunc("GET /v1/thought-workshop/community/publications/{publication}/assets/{asset}/content", handle(func(w http.ResponseWriter, r *http.Request) error { return a.communityFile(w, r, false) }))
}
