package httpapi

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (h communityMediaHarness) transition(restore bool, revision int, key string) *httptest.ResponseRecorder {
	base := "/v1/thought-workshop/knowledge-bases/" + h.library
	expected := strconv.Itoa(revision)
	if restore {
		return h.knowledgeRequest("POST", base+"/restore", `{"expected_revision":`+expected+"}", key)
	}
	return h.knowledgeRequest("DELETE", base+"?expected_revision="+expected, "", key)
}

type transitionState struct {
	revision, publicationRevision int
	deleted, active               bool
}

func (h communityMediaHarness) transitionState(t *testing.T) transitionState {
	t.Helper()
	var s transitionState
	err := h.db.QueryRow(`SELECT k.revision,p.revision,k.deleted_at IS NOT NULL,p.active
 FROM thought_knowledge_bases k JOIN thought_publications p ON p.knowledge_base_id=k.id
 WHERE k.id=? AND k.owner_user_id=p.owner_user_id`, h.library).Scan(&s.revision, &s.publicationRevision, &s.deleted, &s.active)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestKnowledgeTransitionGuards(t *testing.T) {
	for _, tc := range []struct {
		name    string
		restore bool
	}{{"trash", false}, {"restore", true}} {
		t.Run(tc.name, func(t *testing.T) {
			h := communityMediaFixture(t, nil, true)
			h.cookies = loginAccount(t, h, "owner")
			if tc.restore {
				if w := h.transition(false, h.transitionState(t).revision, "seed"); w.Code != 200 {
					t.Fatal("trash", w.Code)
				}
			}
			initial := h.transitionState(t)
			apply := func() *httptest.ResponseRecorder { return h.transition(tc.restore, initial.revision, "transition") }
			for i, stage := range []string{"after-lock", "in-transaction", "before-commit"} {
				h.authority.revokeAt = h.authority.checks + 2 + i
				w := apply()
				h.authority.revokeAt = 0
				if got := h.transitionState(t); w.Code != 401 || strings.Contains(w.Body.String(), h.asset) || got != initial {
					t.Fatalf("%s revoked: status=%d, before=%+v after=%+v", stage, w.Code, initial, got)
				}
			}
			saved := apply()
			final := h.transitionState(t)
			if saved.Code != 200 || final.deleted == tc.restore || final.active || final.revision != initial.revision+1 {
				t.Fatal("retry", saved.Code, final)
			}
			h.authority.revokeAt = h.authority.checks + 2
			w := apply()
			h.authority.revokeAt = 0
			if w.Code != 401 || strings.Contains(w.Body.String(), h.asset) {
				t.Fatalf("revoked replay status=%d", w.Code)
			}
			if w := apply(); w.Code != 200 || w.Body.String() != saved.Body.String() || h.transitionState(t) != final {
				t.Fatal("receipt replay", w.Code)
			}
			if w := h.transition(!tc.restore, initial.revision, "transition"); w.Code != 409 || !strings.Contains(w.Body.String(), "idempotency_conflict") {
				t.Fatal("changed operation", w.Code)
			}
			if _, err := h.db.Exec(`UPDATE project_operation_receipts SET result=json_set(result,'$.id','foreign') WHERE request_id='transition'`); err != nil {
				t.Fatal(err)
			}
			if w := apply(); w.Code != 503 || strings.Contains(w.Body.String(), "foreign") {
				t.Fatal("corrupt receipt", w.Code)
			}
		})
	}
}

func TestKnowledgeTransitionIgnoredUpdate(t *testing.T) {
	for _, target := range []string{"deleted_at ON thought_knowledge_bases", "active ON thought_publications"} {
		t.Run(target, func(t *testing.T) {
			h := communityMediaFixture(t, nil, true)
			h.cookies = loginAccount(t, h, "owner")
			before := h.transitionState(t)
			if _, err := h.db.Exec("CREATE TRIGGER ignore_transition BEFORE UPDATE OF " + target + " BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
			w := h.transition(false, before.revision, "trash")
			if _, err := h.db.Exec("DROP TRIGGER ignore_transition"); err != nil {
				t.Fatal(err)
			}
			if got := h.transitionState(t); w.Code != 409 || got != before {
				t.Fatalf("ignored write status=%d, before=%+v after=%+v", w.Code, before, got)
			}
			if w := h.transition(false, before.revision, "trash"); w.Code != 200 || !h.transitionState(t).deleted {
				t.Fatal("retry", w.Code)
			}
		})
	}
}

// Hold the only provider connection after HTTP authentication, then revoke the
// session before receipt lookup can finish. Exercise both a miss and a hit.
func TestKnowledgeTransitionRevokedWhileWaiting(t *testing.T) {
	for _, mode := range []string{"new", "replay"} {
		t.Run(mode, func(t *testing.T) {
			h := communityMediaFixture(t, nil, true)
			h.cookies = loginAccount(t, h, "owner")
			revision := h.transitionState(t).revision
			apply := func() *httptest.ResponseRecorder { return h.transition(false, revision, "blocked") }
			if mode == "replay" && apply().Code != 200 {
				t.Fatal("failed to create receipt")
			}
			before := h.transitionState(t)
			waits := h.db.Stats().WaitCount
			tx, err := h.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- apply() }()
			deadline := time.Now().Add(3 * time.Second)
			for h.db.Stats().WaitCount == waits {
				if time.Now().After(deadline) {
					tx.Rollback()
					t.Fatal("did not block", (<-done).Code)
				}
				time.Sleep(time.Millisecond)
			}
			h.authority.blocked.Store(true)
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			w := <-done
			h.authority.blocked.Store(false)
			if got := h.transitionState(t); w.Code != 401 || strings.Contains(w.Body.String(), h.asset) || got != before {
				t.Fatalf("blocked %s status=%d leaked=%v before=%+v after=%+v", mode, w.Code, strings.Contains(w.Body.String(), h.asset), before, got)
			}
			if w := apply(); w.Code != 200 || h.transitionState(t).revision != revision+1 {
				t.Fatal("retry", w.Code)
			}
		})
	}
}
