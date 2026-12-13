package httpapi

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestKnowledgeNoteWriteLifecycle(t *testing.T) {
	for _, action := range []string{"put", "operations", "history", "trash", "restore", "purge"} {
		t.Run(action, func(t *testing.T) {
			h := communityMediaFixture(t, nil, true)
			h.cookies = loginAccount(t, h, "owner")
			path := "/v1/thought-workshop/notes/" + h.note
			method, body := "POST", ""
			expected := int64(0)
			knowledge := h.transitionState(t).revision
			trashPath := fmt.Sprintf("%s?expected_revision=0&expected_knowledge_revision=%d", path, knowledge)
			switch action {
			case "put":
				method = "PUT"
				body = fmt.Sprintf(`{"knowledge_base_id":%q,"expected_revision":0,"title":"Updated","document":{"type":"doc","content":[{"type":"paragraph"}]}}`, h.library)
			case "operations":
				path += "/operations"
				body = `{"expected_revision":0,"request_id":"note-operations","operations":[{"action":"replace","path":[0],"value":{"type":"paragraph"}}]}`
			case "history":
				history, err := h.store.History(t.Context(), "owner", h.note, nil, 10)
				if err != nil || len(history.Items) == 0 {
					t.Fatal("history", err)
				}
				path += "/history/" + history.Items[0].ID + "/restore"
				body = `{"expected_revision":0}`
			case "trash":
				method, path = "DELETE", trashPath
			case "restore", "purge":
				if w := h.knowledgeRequest("DELETE", trashPath, "", "setup"); w.Code != 200 {
					t.Fatal("setup", w.Code, w.Body.String())
				}
				expected = 1
				if action == "restore" {
					path += "/restore"
					body = fmt.Sprintf(`{"expected_revision":1,"expected_knowledge_revision":%d}`, knowledge+1)
				} else {
					method = "DELETE"
					path = fmt.Sprintf("%s?expected_revision=1&expected_knowledge_revision=%d&permanent=true", path, knowledge+1)
				}
			}
			submit := func() *httptest.ResponseRecorder { return h.knowledgeRequest(method, path, body, "note-"+action) }
			before := h.transitionState(t)
			for _, offset := range []int{2, 3, 4} {
				h.authority.revokeAt = h.authority.checks + offset
				w := submit()
				h.authority.revokeAt = 0
				cur, err := h.store.GetNote(t.Context(), "owner", h.note)
				if w.Code != 401 || err != nil || cur.Revision != expected || h.transitionState(t) != before || strings.Contains(w.Body.String(), h.library) {
					t.Fatalf("check %d: %d revision %d, %v", offset, w.Code, cur.Revision, err)
				}
			}
			if action == "put" {
				if _, err := h.db.Exec("CREATE TRIGGER hold_title BEFORE UPDATE OF title ON thought_notes BEGIN SELECT RAISE(IGNORE); END"); err != nil {
					t.Fatal(err)
				}
				w := submit()
				if _, err := h.db.Exec("DROP TRIGGER hold_title"); err != nil {
					t.Fatal(err)
				}
				current, err := h.store.GetNote(t.Context(), "owner", h.note)
				if err != nil || w.Code != 409 || current.Revision != 0 {
					t.Fatal("ignored save", w.Code, current.Revision, err)
				}
				h.checkDelivery(t, "note", "note-put", submit)
			}
			saved := submit()
			if saved.Code != 200 {
				t.Fatalf("retry %d: %s", saved.Code, saved.Body.String())
			}
			h.authority.revokeAt = h.authority.checks + 2
			replay := submit()
			h.authority.revokeAt = 0
			if replay.Code != 401 || strings.Contains(replay.Body.String(), h.library) {
				t.Fatal("replay after session ended", replay.Code)
			}
			replay = submit()
			if action == "purge" {
				if replay.Code != 410 || strings.Contains(replay.Body.String(), h.library) {
					t.Fatal("purged result", replay.Code)
				}
			} else if replay.Code != 200 || replay.Body.String() != saved.Body.String() {
				t.Fatal("replay lost original snapshot", replay.Code)
			}
		})
	}
}
