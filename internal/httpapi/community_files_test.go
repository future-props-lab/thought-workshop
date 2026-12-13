package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/core-client"
	"github.com/future-props-lab/fpl-core/packages/go/protocol"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/process"
	"github.com/future-props-lab/thought-workshop/internal/community"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/schema"
	"github.com/future-props-lab/thought-workshop/internal/storage"
)

type communityMediaAuthority struct {
	blocked  atomic.Bool
	revoked  bool
	revokeAt int
	checks   int
	account  string
}

func (a *communityMediaAuthority) id() string {
	if a.account != "" {
		return a.account
	}
	return "reader"
}

func (*communityMediaAuthority) ApplicationID() string { return "dsh-thought-workshop" }
func (a *communityMediaAuthority) Exchange(context.Context, string) (client.Credentials, error) {
	return client.Credentials{Token: a.id() + "-session", Account: protocol.Account{ID: a.id(), Role: "user", Active: true}}, nil
}
func (a *communityMediaAuthority) Introspect(context.Context, string) (client.Session, error) {
	a.checks++
	if a.blocked.Load() || a.revoked || a.checks == a.revokeAt {
		return client.Session{}, &client.Error{Status: 401, Code: "unauthorized", Detail: "reader revoked"}
	}
	return client.Session{Account: protocol.Account{ID: a.id(), Role: "user", Active: true}, ID: "reader-browser", Expires: time.Now().Add(time.Hour).Unix()}, nil
}
func (a *communityMediaAuthority) Revoke(context.Context, string) error { a.revoked = true; return nil }
func (a *communityMediaAuthority) Directory(_ context.Context, id string, ids, names []string) (client.Directory, error) {
	return client.Directory{Caller: client.DirectoryCaller{DirectoryAccount: client.DirectoryAccount{ID: id, Active: true}, PlatformRole: "user"}, Profiles: []client.DirectoryAccount{}}, nil
}

type communityMediaEngine struct {
	actual mediarender.ImageEngine
	after  func()
}

func (e communityMediaEngine) Thumbnail(ctx context.Context, r io.ReaderAt, n int64, size int) (mediarender.Image, error) {
	image, err := e.actual.Thumbnail(ctx, r, n, size)
	if e.after != nil {
		e.after()
	}
	return image, err
}

type communityMediaHarness struct {
	handler                  http.Handler
	cookies                  []*http.Cookie
	authority                *communityMediaAuthority
	store                    *storage.Store
	db                       *sql.DB
	filesDB                  *sql.DB
	publication, asset, note string
	library                  string
	original                 []byte
}

func (h communityMediaHarness) request(method, path, etag string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:9363"+path, nil)
	r.Header.Set("Origin", "http://127.0.0.1:9363")
	if etag != "" {
		r.Header.Set("If-None-Match", etag)
	}
	for _, c := range h.cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, r)
	return w
}
func communityMediaPython(t *testing.T) mediarender.PythonEngine {
	t.Helper()
	python, script := os.Getenv("FPL_TEST_MEDIA_ENGINE_PYTHON"), os.Getenv("FPL_TEST_MEDIA_ENGINE_SCRIPT")
	if python == "" || script == "" {
		t.Skip("explicit independent media engine required")
	}
	return mediarender.PythonEngine{Python: python, Script: script}
}
func communityMediaFixture(t *testing.T, renderer *mediarender.Renderer, svg bool) communityMediaHarness {
	t.Helper()
	ctx := context.Background()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	os.Chmod(root, 0700)
	if err := schema.Initialize(ctx, root); err != nil {
		t.Fatal(err)
	}
	db, err := schema.Open(ctx, root, "thought")
	if err != nil {
		t.Fatal(err)
	}
	filesDB, err := schema.Open(ctx, root, "assets")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(); filesDB.Close() })
	files, err := assets.New(ctx, filesDB, filepath.Join(root, "assets"))
	if err != nil {
		t.Fatal(err)
	}
	refs, err := retention.New(db, files, "thought_reference_mutations", "thought")
	if err != nil {
		t.Fatal(err)
	}
	store := storage.New(db, files, refs)
	data := []byte(`<svg width="800" height="200"><rect width="800" height="200" fill="#123456"/></svg>`)
	mime, name := "image/svg+xml", "原件.svg"
	if !svg {
		picture := image.NewRGBA(image.Rect(0, 0, 800, 200))
		for y := 0; y < 200; y++ {
			for x := 400; x < 800; x++ {
				picture.SetRGBA(x, y, color.RGBA{R: 12, G: 34, B: 56, A: 255})
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, picture); err != nil {
			t.Fatal(err)
		}
		data = b.Bytes()
		mime, name = "image/png", "原件.png"
	}
	file, err := files.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "community-media", Filename: name, MIME: mime, Data: data, MaxBytes: 4 << 20})
	if err != nil {
		t.Fatal(err)
	}
	f, _, err := files.Content(ctx, "owner", file.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, _ = io.ReadAll(f)
	f.Close()
	body, err := document.ParseKnowledge([]byte(`{"title":"Published media"}`), false)
	if err != nil {
		t.Fatal(err)
	}
	base, err := store.CreateKnowledge(ctx, "owner", "media-library", body, storage.Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"title": base.Title, "cover_asset_id": file.ID, "expected_revision": 0})
	cover, err := document.ParseKnowledge(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PutKnowledge(ctx, "owner", base.ID, "set-media-cover", cover, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(map[string]any{"knowledge_base_id": base.ID, "expected_knowledge_revision": 1, "title": "Image article", "document": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "image", "attrs": map[string]any{"assetId": file.ID}}}}})
	noteBody, err := document.ParseNote("ThoughtNoteCreate", raw)
	if err != nil {
		t.Fatal(err)
	}
	note, err := store.CreateNote(ctx, "owner", "media-note", noteBody, storage.Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(map[string]any{"expected_revision": 0, "title": base.Title, "articles": []any{map[string]any{"note_id": note.ID, "expected_revision": 0, "visibility": "public", "members": []any{}}}})
	publish, err := community.DecodePublish(raw)
	if err != nil {
		t.Fatal(err)
	}
	access := storage.CommunityAccess{Actor: community.Actor{UserID: "owner", OwnerID: "owner", PlatformRole: "admin"}, Refresh: func(context.Context) error { return nil }, Profiles: func(context.Context, []string, []string) ([]community.Profile, error) {
		return []community.Profile{{ID: "owner", Username: "owner", Active: true}}, nil
	}}
	result, err := store.PublishCommunity(ctx, access, base.ID, "publish-media", publish)
	if err != nil {
		t.Fatal(err)
	}
	authority := &communityMediaAuthority{}
	host, err := apphost.New(apphost.Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: authority, SessionSecret: bytes.Repeat([]byte("s"), 32)})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(Thought{Store: store, Accounts: authority, Renderer: renderer}).Install(mux)
	h := communityMediaHarness{handler: host.Handler(mux), authority: authority, store: store, db: db, filesDB: filesDB, publication: result.Publication.ID, asset: file.ID, note: note.ID, library: base.ID, original: data}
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
	h.cookies = w.Result().Cookies()
	return h
}
func (h communityMediaHarness) coverPath() string {
	return "/v1/thought-workshop/community/publications/" + h.publication + "/cover"
}
func TestCommunityCoverActualRasterSizesPixelsAndFreshConditional(t *testing.T) {
	h := communityMediaFixture(t, mediarender.New(communityMediaPython(t)), false)
	for _, size := range []int{128, 320, 640, 1280} {
		path := h.coverPath() + "?size=" + strconv.Itoa(size)
		w := h.request("GET", path, "")
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/webp" || w.Body.Len() < 16 {
			t.Fatal(size, w.Code, w.Body.String())
		}
		checkCommunityWebP(t, w.Body.Bytes(), min(size, 800), min(size, 800)/4)
		tag := w.Header().Get("ETag")
		checks := h.authority.checks
		head := h.request("HEAD", path, tag)
		if head.Code != 304 || head.Body.Len() != 0 || h.authority.checks <= checks {
			t.Fatal("HEAD/conditional lacked fresh original lease", head.Code)
		}
	}
	raw := h.request("GET", h.coverPath(), "")
	if raw.Code != 200 || raw.Header().Get("Content-Type") != "image/png" || !bytes.Equal(raw.Body.Bytes(), h.original) {
		t.Fatal("absent size did not preserve original")
	}
	if _, err := h.db.Exec(`UPDATE thought_publications SET active=0,revision=revision+1 WHERE id=?`, h.publication); err != nil {
		t.Fatal(err)
	}
	revoked := h.request("GET", h.coverPath()+"?size=128", `"old-cache"`)
	if revoked.Code != 404 || revoked.Header().Get("Content-Type") == "image/webp" {
		t.Fatal("unpublished cover used cached image", revoked.Code)
	}
}
func TestCommunitySVGSizeKeepsExactOriginalAndSandboxWithoutEngine(t *testing.T) {
	h := communityMediaFixture(t, nil, true)
	for _, query := range []string{"", "?size=128", "?size=1280"} {
		w := h.request("GET", h.coverPath()+query, "")
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/svg+xml" || !bytes.Equal(w.Body.Bytes(), h.original) || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Fatal("SVG original semantics changed", query, w.Code)
		}
	}
	if w := h.request("GET", h.coverPath()+"?size=256", ""); w.Code != 422 {
		t.Fatal("SVG bypassed size contract", w.Code)
	}
}
func TestCommunityLateScopeRevocationDuringActualRenderReturnsNoImage(t *testing.T) {
	for _, change := range []string{"publication", "article", "identity"} {
		t.Run(change, func(t *testing.T) {
			var h communityMediaHarness
			engine := communityMediaEngine{actual: communityMediaPython(t), after: func() {
				var err error
				switch change {
				case "publication":
					_, err = h.db.Exec(`UPDATE thought_publications SET active=0,revision=revision+1 WHERE id=?`, h.publication)
				case "article":
					_, err = h.db.Exec(`UPDATE thought_published_articles SET active=0,revision=revision+1 WHERE publication_id=? AND note_id=?`, h.publication, h.note)
				case "identity":
					h.authority.revoked = true
				}
				if err != nil {
					t.Fatal(err)
				}
			}}
			h = communityMediaFixture(t, mediarender.New(engine), false)
			path := h.coverPath() + "?size=320"
			if change == "article" {
				path = "/v1/thought-workshop/community/publications/" + h.publication + "/assets/" + h.asset + "/content?note_id=" + h.note + "&size=320"
			}
			w := h.request("GET", path, "")
			if w.Code == 200 || w.Code == 304 || w.Header().Get("Content-Type") == "image/webp" {
				t.Fatal("revoked original scope returned derivative", change, w.Code)
			}
		})
	}
}
func TestCommunityThumbnailDoesNotInheritPrivateVideoCapability(t *testing.T) {
	h := communityMediaFixture(t, mediarender.NewWithVideo(nil, nil), false)
	if _, err := h.filesDB.Exec(`UPDATE visual_assets SET media_kind='video',mime_type='video/mp4' WHERE id=?`, h.asset); err != nil {
		t.Fatal(err)
	}
	path := "/v1/thought-workshop/community/publications/" + h.publication + "/assets/" + h.asset + "/content?note_id=" + h.note
	w := h.request("GET", path+"&size=128", "")
	if w.Code != 422 || !strings.Contains(w.Body.String(), "thumbnail_unsupported") {
		t.Fatal("private video renderer broadened community Source contract", w.Code, w.Body.String())
	}
	// Omitting size retains the authorized original-content contract.
	if raw := h.request("GET", path, ""); raw.Code != 200 || !bytes.Equal(raw.Body.Bytes(), h.original) {
		t.Fatal("original article bytes changed", raw.Code)
	}
}

func TestCommunityMissingRasterEngineIsExplicitAndSizeValidationIsNotIgnored(t *testing.T) {
	h := communityMediaFixture(t, nil, false)
	if w := h.request("GET", h.coverPath()+"?size=320", ""); w.Code != 503 {
		t.Fatal("missing engine", w.Code, w.Body.String())
	}
	for _, size := range []string{"", "+320", "256", "320.0"} {
		w := h.request("GET", h.coverPath()+"?size="+size, "")
		if w.Code != 422 {
			t.Fatal("invalid community size accepted", size, w.Code)
		}
	}
}
func checkCommunityWebP(t *testing.T, data []byte, width, height int) {
	t.Helper()
	engine := communityMediaPython(t)
	path := filepath.Join(t.TempDir(), "actual.webp")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	script := `from PIL import Image
import sys,json
with Image.open(sys.argv[1]) as source:
 im=source.convert("RGBA")
 print(json.dumps({"width":im.width,"height":im.height,"alpha":im.getchannel("A").getextrema(),"pixel":im.getpixel((im.width-2,im.height//2))}))`
	result, err := process.Run(context.Background(), process.Options{Executable: engine.Python, Args: []string{"-I", "-B", "-c", script, path}, MaxStdout: 4096, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal("actual WebP decode", err)
	}
	var got struct {
		Width, Height int
		Alpha         [2]int
		Pixel         [4]int
	}
	if json.Unmarshal(result.Output, &got) != nil || got.Width != width || got.Height != height || got.Alpha != [2]int{0, 255} || got.Pixel[3] != 255 || absMedia(got.Pixel[0]-12) > 6 || absMedia(got.Pixel[1]-34) > 6 || absMedia(got.Pixel[2]-56) > 6 {
		t.Fatal("actual WebP dimensions/alpha/pixels", got)
	}
}
func absMedia(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
