package httpapi

import (
	"io"
	"net/http"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/thought-workshop/internal/storage"
)

func (a Thought) installImports(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/thought-workshop/imports", handle(func(w http.ResponseWriter, r *http.Request) error {
		p, err := principal(r, true)
		if err != nil {
			return err
		}
		var expected *int64
		if r.URL.Query().Has("expected_revision") {
			value, err := integer(r, "expected_revision", 0)
			if err != nil || value < 0 {
				return fault.New(422, "validation_error", "导入修订号无效")
			}
			expected = &value
		}
		r.Body = http.MaxBytesReader(w, r.Body, (8<<30)+(1<<20))
		reader, err := r.MultipartReader()
		if err != nil {
			return fault.New(422, "invalid_upload", "需要 multipart 备份文件")
		}
		part, err := reader.NextPart()
		if err != nil || part.FormName() != "upload" || part.FileName() == "" {
			if part != nil {
				part.Close()
			}
			return fault.New(422, "invalid_upload", "需要一个 upload 备份文件")
		}
		defer part.Close()
		request := r.Header.Get("Idempotency-Key")
		if request == "" {
			request = operation(r)
		}
		w.Header().Set("X-FPL-Operation-ID", request)
		complete := func() error {
			if err := part.Close(); err != nil {
				return err
			}
			next, err := reader.NextPart()
			if next != nil {
				next.Close()
			}
			if err != io.EOF {
				return fault.New(422, "invalid_upload", "一次只允许导入一个备份文件")
			}
			return nil
		}
		result, err := a.Store.ImportBackup(r.Context(), p.OwnerID, request, part, storage.ImportOptions{Into: r.URL.Query().Get("knowledge_base_id"), Expected: expected, Staging: a.Staging, Author: author(p), Authorize: func() error { return p.Refresh(r.Context()) }, CompleteUpload: complete})
		if err != nil {
			return err
		}
		jsonio.Write(w, 200, result)
		return nil
	}))
}
