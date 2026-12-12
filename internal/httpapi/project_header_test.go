package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestKnowledgeCreationRequestHeader(t *testing.T) {
	h := communityMediaFixture(t, nil, true)
	cookies := loginAccount(t, h, "owner")
	const origin = "http://127.0.0.1:9363"
	call := func(title string, want int, ids ...string) string {
		t.Helper()
		r := httptest.NewRequest("POST", origin+"/v1/thought-workshop/knowledge-bases", strings.NewReader(`{"title":"`+title+`"}`))
		for _, c := range cookies {
			r.AddCookie(c)
		}
		r.Header.Set("Origin", origin)
		r.Header.Set("X-CSRF-Token", testCSRF())
		for _, id := range ids {
			r.Header.Add("X-FPL-Operation-ID", id)
		}
		w := httptest.NewRecorder()
		h.handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("create status %d want %d", w.Code, want)
		}
		return w.Header().Get("X-FPL-Operation-ID")
	}
	call("Title", 422, "")
	call("Title", 422, "one", "two")
	call("Title", 422, strings.Repeat("x", 65))
	first := call("Title", 200)
	if first == "" || first == call("Title", 200) {
		t.Fatal("missing header must start a fresh creation")
	}
	if call("Title", 200, "one,two") != "one,two" {
		t.Fatal("one field is one identifier")
	}
	call("Other", 409, "one,two")
}
