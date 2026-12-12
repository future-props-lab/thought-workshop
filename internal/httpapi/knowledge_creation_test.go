package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestKnowledgeCreateGuards(t *testing.T) {
	h := communityMediaFixture(t, nil, true)
	cookies := loginAccount(t, h, "creator")
	db, filesDB, auth := h.db, h.filesDB, h.authority
	call := func(method, path, body, operation string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:9363"+path, strings.NewReader(body))
		r.Header.Set("Origin", "http://127.0.0.1:9363")
		r.Header.Set("X-FPL-Operation-ID", operation)
		r.Header.Set("X-CSRF-Token", testCSRF())
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.handler.ServeHTTP(w, r)
		return w
	}
	const input = `{"title":"Synthetic"}`
	const path = "/v1/thought-workshop/knowledge-bases"
	create := func(id string) int { return call("POST", path, input, id).Code }
	count := func() int {
		t.Helper()
		var n int
		if err := db.QueryRow("SELECT count(*) FROM thought_knowledge_bases WHERE title='Synthetic'").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	assertNoPrepared := func(t *testing.T) {
		t.Helper()
		var n int
		if err := filesDB.QueryRow("SELECT count(*) FROM asset_reference_intents WHERE state='prepared'").Scan(&n); err != nil || n != 0 {
			t.Fatalf("pending reference intents %d: %v", n, err)
		}
	}
	// Pin the single SQLite connection until the authenticated request is waiting.
	t.Run("waiting-for-write", func(t *testing.T) {
		n := count()
		waits := db.Stats().WaitCount
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		done := make(chan int, 1)
		go func() { done <- create("blocked") }()
		deadline := time.Now().Add(3 * time.Second)
		for db.Stats().WaitCount == waits {
			if time.Now().After(deadline) {
				tx.Rollback()
				t.Fatal("request did not wait", <-done)
			}
			time.Sleep(time.Millisecond)
		}
		auth.blocked.Store(true)
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		status := <-done
		auth.blocked.Store(false)
		if status != 401 || count() != n {
			t.Fatalf("status %d; inserted %d", status, count()-n)
		}
		assertNoPrepared(t)
	})
	for i, key := range []string{"before-reserve", "before-write", "before-commit"} {
		t.Run(key, func(t *testing.T) {
			n := count()
			auth.revokeAt = auth.checks + 2 + i
			status := create(key)
			auth.revokeAt = 0
			if status != 401 || count() != n {
				t.Fatalf("status %d; inserted %d", status, count()-n)
			}
			assertNoPrepared(t)
			if status = create(key); status != 200 || count() != n+1 {
				t.Fatalf("retry %d; inserted %d", status, count()-n)
			}
		})
	}
	for _, table := range []string{"thought_knowledge_bases", "thought_notes", "thought_note_history"} {
		t.Run("ignore_"+table, func(t *testing.T) {
			n := count()
			if _, err := db.Exec("CREATE TRIGGER ignore_insert BEFORE INSERT ON " + table + " BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
			status := create(table)
			if _, err := db.Exec("DROP TRIGGER ignore_insert"); err != nil {
				t.Fatal(err)
			}
			if status != 503 || count() != n {
				t.Fatalf("status %d; inserted %d", status, count()-n)
			}
			assertNoPrepared(t)
			if status = create(table); status != 200 || count() != n+1 {
				t.Fatalf("retry %d; inserted %d", status, count()-n)
			}
		})
	}
	created := call("POST", path, input, "receipt")
	if created.Code != 200 {
		t.Fatal(created.Code, created.Body.String())
	}
	var saved struct{ ID string }
	if err := json.Unmarshal(created.Body.Bytes(), &saved); err != nil || saved.ID == "" {
		t.Fatal(err)
	}
	auth.revokeAt = auth.checks + 2
	if status := create("receipt"); status != 401 {
		t.Error("revoked replay", status)
	}
	auth.revokeAt = 0
	if w := call("DELETE", path+"/"+saved.ID+"?expected_revision=0", "", "delete"); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	for range 2 {
		if w := call("POST", path, input, "receipt"); w.Code != 404 || !strings.Contains(w.Body.String(), "knowledge_base_trashed") {
			t.Error("deleted replay", w.Code, w.Body.String())
		}
	}
	if w := call("POST", path, strings.Replace(input, "Synthetic", "Other", 1), "receipt"); w.Code != 409 {
		t.Error("conflicting replay", w.Code)
	}
	if w := call("POST", path+"/"+saved.ID+"/restore", `{"expected_revision":1}`, "restore"); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := call("POST", path, input, "receipt"); w.Code != 200 || w.Body.String() != created.Body.String() {
		t.Error("restored replay", w.Code)
	}
	if status := create("corrupt"); status != 200 {
		t.Fatal(status)
	}
	updated, err := db.Exec(`UPDATE project_operation_receipts SET result=json_set(result,'$.id','wrong') WHERE request_id='corrupt'`)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := updated.RowsAffected(); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if status := create("corrupt"); status != 503 {
		t.Error("corrupt receipt", status)
	}
}
