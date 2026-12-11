package httpapi

import (
	"io"
	"net/http"
	"path/filepath"
	"regexp"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/google/uuid"
)

const thoughtUploadMaximum = int64(200 << 20)

var thoughtUploadKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func (a Thought) installUploads(mux *http.ServeMux) {
	for _, kind := range []string{"images", "attachments"} {
		mux.HandleFunc("POST /v1/thought-workshop/"+kind, handle(func(w http.ResponseWriter, r *http.Request) error {
			p, err := principal(r, true)
			if err != nil {
				return err
			}
			if a.Store == nil || a.Store.Assets == nil {
				return fault.New(503, "thought_upload_unavailable", "上传组件尚未连接")
			}
			request := r.Header.Get("Idempotency-Key")
			if request == "" {
				request = uuid.NewString()
			} else if !thoughtUploadKey.MatchString(request) {
				return fault.New(422, "validation_error", "上传操作编号无效")
			}
			data, name, mime, err := thoughtUpload(w, r, thoughtUploadMaximum)
			if err != nil {
				return err
			}
			file, err := a.Store.Assets.UploadLibrary(r.Context(), p.OwnerID, assets.Upload{
				RequestID: request,
				Filename:  name,
				MIME:      mime,
				Data:      data,
				MaxBytes:  thoughtUploadMaximum,
			})
			if err != nil {
				return err
			}
			if kind == "images" {
				jsonio.Write(w, 200, map[string]string{"asset_id": file.ID})
				return nil
			}
			jsonio.Write(w, 200, map[string]any{
				"asset_id":  file.ID,
				"filename":  file.OriginalFilename,
				"mime_type": file.MIMEType,
				"byte_size": file.ByteSize,
			})
			return nil
		}))
	}
}

// thoughtUpload accepts exactly one "upload" part and bounds the bytes before
// the asset store sees them. Other parts and fields are rejected, not ignored.
func thoughtUpload(w http.ResponseWriter, r *http.Request, maximum int64) ([]byte, string, string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maximum+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return nil, "", "", fault.New(413, "file_too_large", "文件超过上传大小限制")
	}
	defer r.MultipartForm.RemoveAll()
	files := r.MultipartForm.File["upload"]
	if len(r.MultipartForm.File) != 1 || len(files) != 1 || len(r.MultipartForm.Value) != 0 {
		return nil, "", "", fault.New(422, "invalid_upload", "需要一份上传文件")
	}
	header := files[0]
	file, err := header.Open()
	if err != nil {
		return nil, "", "", fault.New(422, "invalid_upload", "上传文件不可用")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maximum+1))
	if err != nil {
		return nil, "", "", err
	}
	if int64(len(data)) > maximum {
		return nil, "", "", fault.New(413, "file_too_large", "文件超过上传大小限制")
	}
	return data, filepath.Base(header.Filename), header.Header.Get("Content-Type"), nil
}
