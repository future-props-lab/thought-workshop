package httpapi

import (
	"context"
	"fmt"
	"mime"
	"net/http"
	"slices"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assetapi"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func (a Thought) communityFile(w http.ResponseWriter, r *http.Request, cover bool) error {
	p, err := apphost.Current(r.Context())
	if err != nil {
		return err
	}
	if p.Actor.AuthKind != "session" || !slices.Contains(p.Actor.Scopes, "studio:read") {
		return fault.New(404, "not_found", "内容不存在或不可访问")
	}
	// Source community size is optional. SVG remains the exact separately
	// authorized original even when size was requested; only raster is derived.
	size := 0
	if r.URL.Query().Has("size") {
		size, err = assetapi.ThumbnailSize(r.URL.Query())
		if err != nil {
			return err
		}
	}
	file, asset, lease, err := a.Store.OpenCommunityFileLease(r.Context(), a.communityAccess(p), r.PathValue("publication"), r.PathValue("asset"), r.URL.Query().Get("note_id"), cover)
	if err != nil {
		return err
	}
	defer file.Close()
	if size != 0 && asset.MIMEType != "image/svg+xml" {
		// The published-community Source contract accepts image thumbnails only;
		// a private-file video capability must not broaden this article endpoint.
		if asset.Kind != "image" {
			return fault.New(422, "thumbnail_unsupported", "此素材暂不支持缩略预览")
		}
		renderer := a.Renderer
		if renderer == nil {
			renderer = mediarender.New(nil)
		}
		result, err := renderer.Thumbnail(r.Context(), mediarender.Source{File: file, Owner: asset.OwnerID, AssetID: asset.ID, Kind: asset.Kind, MIME: asset.MIMEType, Revision: asset.Revision, ByteSize: asset.ByteSize, Revalidate: func(ctx context.Context) error { return lease.Revalidate(ctx) }}, mediarender.Variant{Size: size, Page: 1})
		if err != nil {
			return err
		}
		if err := lease.Revalidate(r.Context()); err != nil {
			return err
		}
		w.Header().Set("Cache-Control", "no-store")
		assetapi.WriteThumbnail(w, r, asset.OriginalFilename, asset.Revision, result)
		return nil
	}
	if err := lease.Revalidate(r.Context()); err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", asset.MIMEType)
	w.Header().Set("X-Fpl-File-Revision", fmt.Sprint(asset.Revision))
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
