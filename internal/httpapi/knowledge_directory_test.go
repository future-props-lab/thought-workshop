package httpapi

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestKnowledgeDirectoryWrites(t *testing.T) {
	for _, action := range []string{"documents", "notes", "move"} {
		t.Run(action, func(t *testing.T) {
			h := communityMediaFixture(t, nil, true)
			h.cookies = loginAccount(t, h, "owner")
			initial := h.transitionState(t)
			path := "/v1/thought-workshop/knowledge-bases/" + h.library + "/" + action
			body := fmt.Sprintf(`{"title":"New item","kind":"note","expected_revision":%d}`, initial.revision)
			switch action {
			case "notes":
				path = "/v1/thought-workshop/notes"
				body = fmt.Sprintf(`{"title":"New item","kind":"note","knowledge_base_id":%q,"expected_knowledge_revision":%d}`, h.library, initial.revision)
			case "move":
				body = fmt.Sprintf(`{"item_id":%q,"expected_revision":%d}`, h.note, initial.revision)
			}
			submit := func() *httptest.ResponseRecorder { return h.knowledgeRequest("POST", path, body, "directory-"+action) }
			privateResult := func(body string) bool {
				return strings.Contains(body, h.note) || strings.Contains(body, "New item") || strings.Contains(body, `"current"`)
			}
			for _, offset := range []int{2, 3, 4} {
				h.authority.revokeAt = h.authority.checks + offset
				w := submit()
				h.authority.revokeAt = 0
				if got := h.transitionState(t); w.Code != 401 || got != initial || privateResult(w.Body.String()) {
					t.Fatalf("check %d: status=%d, revision %d to %d", offset, w.Code, initial.revision, got.revision)
				}
			}
			events, status := []string{"INSERT"}, 503
			if action == "move" {
				events, status = []string{"UPDATE OF parent_id", "UPDATE OF position"}, 409
			}
			for _, event := range events {
				if _, err := h.db.Exec("CREATE TRIGGER hold_note BEFORE " + event + " ON thought_notes BEGIN SELECT RAISE(IGNORE); END"); err != nil {
					t.Fatal(err)
				}
				w := submit()
				if _, err := h.db.Exec("DROP TRIGGER hold_note"); err != nil {
					t.Fatal(err)
				}
				if w.Code != status || h.transitionState(t) != initial {
					t.Fatalf("%s returned %d or advanced the revision", event, w.Code)
				}
			}
			saved := submit()
			final := h.transitionState(t)
			if saved.Code != 200 || final.revision != initial.revision+1 {
				t.Fatalf("retry %d at revision %d: %s", saved.Code, final.revision, saved.Body.String())
			}
			h.authority.revokeAt = h.authority.checks + 2
			w := submit()
			h.authority.revokeAt = 0
			if w.Code != 401 || privateResult(w.Body.String()) {
				t.Fatalf("revoked replay %d", w.Code)
			}
			if w = submit(); w.Code != 200 || w.Body.String() != saved.Body.String() || h.transitionState(t) != final {
				t.Fatal("changed receipt or duplicate mutation", w.Code)
			}
		})
	}
}
