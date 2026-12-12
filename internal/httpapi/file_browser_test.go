package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost"
)

func TestFileProjectReferencesOwnerAndLateRevocation(t *testing.T) {
	h := communityMediaFixture(t, nil, true)
	host, err := apphost.New(apphost.Config{Origin: "http://127.0.0.1:9363", CoreOrigin: "http://127.0.0.1:19310", Core: h.authority, SessionSecret: bytes.Repeat([]byte("r"), 32)})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(FileBrowser{Store: h.store}).Install(mux)
	h.handler = host.Handler(mux)
	path := "/v1/app/file-projects/" + h.library + "/references"
	deny := func(want int) {
		t.Helper()
		w := h.request("GET", path, "")
		if w.Code != want || strings.Contains(w.Body.String(), h.asset) {
			t.Fatalf("expected private rejection %d, got %d", want, w.Code)
		}
	}
	h.cookies = nil
	deny(401)
	// This reader can see the community publication but not its owner's private library.
	h.cookies = loginAccount(t, h, "reader")
	deny(404)
	h.cookies = loginAccount(t, h, "owner")
	w := h.request("GET", path, "")
	var body struct {
		IDs []string `json:"asset_ids"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil || !slices.Equal(body.IDs, []string{h.asset}) {
		t.Fatalf("expected cover and note to share one asset: %d", w.Code)
	}
	h.authority.revokeAt = h.authority.checks + 2
	deny(401)
}
