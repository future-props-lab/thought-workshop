package httpapi

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/google/uuid"
)

func (a Thought) installCommunityUploads(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/thought-workshop/community/publications/{publication}/notes/{note}/uploads", communityRoute(true, func(ctx context.Context, p apphost.Principal, request string, r *http.Request, w http.ResponseWriter) (any, error) {
		if p.Actor.AuthKind != "session" {
			return nil, fault.New(404, "not_found", "内容不存在或不可访问")
		}
		if a.Store == nil || a.Store.Assets == nil {
			return nil, fault.New(503, "thought_upload_unavailable", "上传组件尚未连接")
		}
		data, name, mime, err := thoughtUpload(w, r, thoughtUploadMaximum)
		if err != nil {
			return nil, err
		}
		key := r.Header.Get("Idempotency-Key")
		if key == "" {
			key = fmt.Sprintf("%x", sha256.Sum256(data))
		} else if !thoughtUploadKey.MatchString(key) {
			return nil, fault.New(422, "validation_error", "上传操作编号无效")
		}
		file, err := a.Store.UploadCommunityAttachment(ctx, a.communityAccess(p), r.PathValue("publication"), r.PathValue("note"), uploadRequestID(p.Account.ID, r.PathValue("publication"), r.PathValue("note"), key), name, mime, data, thoughtUploadMaximum)
		if err != nil {
			return nil, err
		}
		return map[string]any{"asset_id": file.ID, "filename": file.OriginalFilename, "mime_type": file.MIMEType, "byte_size": file.ByteSize}, nil
	}))
}

// uploadRequestID keeps an editor retry on the same asset while separating the
// same content uploaded to different articles.
func uploadRequestID(user, publication, note, key string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-community-upload\x00"+user+"\x00"+publication+"\x00"+note+"\x00"+key)).String()
}
