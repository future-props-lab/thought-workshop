package httpapi

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testCSRF() string {
	mac := hmac.New(sha256.New, bytes.Repeat([]byte("s"), 32))
	mac.Write([]byte("reader-browser"))
	return hex.EncodeToString(mac.Sum(nil))
}

func loginAccount(t *testing.T, h communityMediaHarness, account string) []*http.Cookie {
	t.Helper()
	h.authority.account = account
	login := httptest.NewRequest("POST", "http://127.0.0.1:9363/v1/app/login", strings.NewReader(`{}`))
	login.Header.Set("Origin", "http://127.0.0.1:9363")
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, login)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	state := w.Result().Cookies()[0]
	exchange := httptest.NewRequest("POST", "http://127.0.0.1:9363/v1/app/session", strings.NewReader(`{"ticket":"code","state":"`+state.Value+`"}`))
	exchange.Header.Set("Origin", "http://127.0.0.1:9363")
	exchange.AddCookie(state)
	w = httptest.NewRecorder()
	h.handler.ServeHTTP(w, exchange)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	return w.Result().Cookies()
}

func multipartUpload(t *testing.T, filename, mime string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("upload", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body, writer.FormDataContentType()
}

func (h communityMediaHarness) upload(t *testing.T, cookies []*http.Cookie, key string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	body, contentType := multipartUpload(t, "note.txt", "text/plain", data)
	r := httptest.NewRequest("POST", "http://127.0.0.1:9363/v1/thought-workshop/community/publications/"+h.publication+"/notes/"+h.note+"/uploads", body)
	r.Header.Set("Origin", "http://127.0.0.1:9363")
	r.Header.Set("Content-Type", contentType)
	r.Header.Set("Idempotency-Key", key)
	r.Header.Set("X-CSRF-Token", testCSRF())
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, r)
	return w
}

func TestCommunityUploadEndpointAuthorizesEditorsAndReplaysByKey(t *testing.T) {
	h := communityMediaFixture(t, nil, true)
	owner := loginAccount(t, h, "owner")
	first := h.upload(t, owner, "article-upload", []byte("editor attachment"))
	if first.Code != 200 {
		t.Fatal(first.Code, first.Body.String())
	}
	var saved map[string]any
	if err := json.Unmarshal(first.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved["filename"] != "note.txt" || saved["mime_type"] != "text/plain" || saved["asset_id"] == "" {
		t.Fatal("upload response", saved)
	}
	replayed := h.upload(t, owner, "article-upload", []byte("editor attachment"))
	if replayed.Code != 200 || !bytes.Equal(first.Body.Bytes(), replayed.Body.Bytes()) {
		t.Fatal("upload replay", replayed.Code, replayed.Body.String())
	}
	reader := loginAccount(t, h, "reader")
	if denied := h.upload(t, reader, "reader-upload", []byte("reader attachment")); denied.Code != 404 {
		t.Fatal("reader uploaded", denied.Code, denied.Body.String())
	}
}

func TestExportSnapshotEndpointsReturnDocumentsAndAssets(t *testing.T) {
	h := communityMediaFixture(t, nil, true)
	owner := loginAccount(t, h, "owner")
	request := func(cookies []*http.Cookie, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "http://127.0.0.1:9363"+path, nil)
		r.Header.Set("Origin", "http://127.0.0.1:9363")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.handler.ServeHTTP(w, r)
		return w
	}
	library := request(owner, "/v1/thought-workshop/knowledge-bases/"+h.library+"/export-snapshot")
	if library.Code != 200 {
		t.Fatal(library.Code, library.Body.String())
	}
	var value map[string]any
	if err := json.Unmarshal(library.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	if documents, _ := value["documents"].([]any); len(documents) != 2 {
		t.Fatal("library snapshot documents", value)
	}
	if assets, _ := value["asset_ids"].([]any); len(assets) != 1 || assets[0] != h.asset {
		t.Fatal("library snapshot assets", value)
	}
	community := request(owner, "/v1/thought-workshop/community/publications/"+h.publication+"/export-snapshot")
	if community.Code != 200 {
		t.Fatal(community.Code, community.Body.String())
	}
	value = map[string]any{}
	if err := json.Unmarshal(community.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	if documents, _ := value["documents"].([]any); len(documents) != 1 {
		t.Fatal("community snapshot documents", value)
	}
}

func TestUnportedEndpointsAnswerExplicitServiceUnavailable(t *testing.T) {
	h := communityMediaFixture(t, nil, true)
	for _, path := range []string{
		"/v1/thought-workshop/notes/" + h.note + "/external-sync",
		"/v1/thought-workshop/community/official-import/preview",
		"/v1/thought-workshop/community/official-links/seed",
	} {
		w := h.request("GET", path, "")
		if w.Code != 503 {
			t.Fatal(path, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "unavailable") {
			t.Fatal(path, w.Body.String())
		}
	}
}
