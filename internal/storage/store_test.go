package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/schema"
)

func fixture(t *testing.T) (*Store, *sql.DB, *sql.DB) {
	t.Helper()
	return openStorageFixture(t, newStorageRoot(t))
}

func newStorageRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := schema.Initialize(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	return root
}

func openStorageFixture(t *testing.T, root string) (*Store, *sql.DB, *sql.DB) {
	t.Helper()
	ctx := t.Context()
	db, err := schema.Open(ctx, root, "thought")
	if err != nil {
		t.Fatal(err)
	}
	files, err := schema.Open(ctx, root, "assets")
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { files.Close(); db.Close() })
	library, err := assets.New(ctx, files, filepath.Join(root, "assets"))
	if err != nil {
		t.Fatal(err)
	}
	refs, err := retention.New(db, library, "thought_reference_mutations", "thought")
	if err != nil {
		t.Fatal(err)
	}
	return New(db, library, refs), db, files
}
func knowledge(t *testing.T, store *Store) KnowledgeBase {
	t.Helper()
	body, err := document.ParseKnowledge([]byte(`{"title":"Synthetic library"}`), false)
	if err != nil {
		t.Fatal(err)
	}
	result, err := store.CreateKnowledge(context.Background(), "owner", "library-once", body, Author{ID: "actor", Name: "Synthetic author"}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func noteBody(t *testing.T, base string, revision int64, content any) document.NoteInput {
	t.Helper()
	value := map[string]any{"knowledge_base_id": base, "expected_knowledge_revision": revision, "title": "Literal %_ note", "tags": []string{"A", "B"}}
	if content != nil {
		value["document"] = content
	}
	raw, _ := json.Marshal(value)
	result, err := document.ParseNote("ThoughtNoteCreate", raw)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func rows(t *testing.T, db *sql.DB, query string) int {
	t.Helper()
	var result int
	if err := db.QueryRow(query).Scan(&result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestKnowledgeCreationReplaysOnceAndPreservesHomeHistory(t *testing.T) {
	store, db, files := fixture(t)
	ctx := context.Background()
	body, err := document.ParseKnowledge([]byte(`{"title":"  Synthetic library  ","description":"Retained"}`), false)
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	ids := make(chan string, 12)
	for range 12 {
		group.Go(func() {
			result, err := store.CreateKnowledge(ctx, "owner", "once", body, Author{ID: "actor", Name: "Synthetic author"}, context.Context.Err)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- result.ID
		})
	}
	group.Wait()
	close(ids)
	id := ""
	for next := range ids {
		if id != "" && id != next {
			t.Fatal("duplicated knowledge base")
		}
		id = next
	}
	base, err := store.GetKnowledge(ctx, "owner", id)
	if err != nil || base.Title != "Synthetic library" || base.Count != 0 {
		t.Fatal(base, err)
	}
	home, err := store.GetNote(ctx, "owner", base.HomeID)
	if err != nil || !home.Home || home.SchemaVersion != 2 || home.Title != "首页" {
		t.Fatal("home contract changed", home, err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_note_history") != 1 || rows(t, files, "SELECT count(*) FROM asset_reference_sets") != 2 {
		t.Fatal("creation did not join home history and both reference outcomes")
	}
	if _, err := store.GetKnowledge(ctx, "foreign", id); err == nil {
		t.Fatal("cross-account knowledge read")
	}
	if _, err := store.GetNote(ctx, "foreign", home.ID); err == nil {
		t.Fatal("cross-account home read")
	}
	if listed, err := store.KnowledgeBases(ctx, "owner", "Synthetic", false); err != nil || len(listed) != 1 || listed[0].Preview == nil {
		t.Fatal("knowledge preview or search failed", err)
	}
}
func TestNoteEditingRetainsHistoricalOriginalsAndOneReceipt(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	image, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "image", Filename: "original.svg", MIME: "image/svg+xml", Data: []byte(`<svg width="20" height="20"><rect width="20" height="20" fill="blue"/></svg>`), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	attachment, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "attachment", Filename: "original.txt", MIME: "text/plain", Data: []byte("Synthetic original"), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "中文🧭"}}}, map[string]any{"type": "image", "attrs": map[string]any{"assetId": image.ID}}, map[string]any{"type": "attachment", "attrs": map[string]any{"assetId": attachment.ID, "filename": "untrusted.txt", "mimeType": "application/octet-stream", "byteSize": 999}}}}
	body := noteBody(t, base.ID, 0, doc)
	created, err := store.CreateNote(ctx, "owner", "create-once", body, Author{ID: "actor", Name: "Author"}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	if created.Position != 1 || created.SchemaVersion != 3 {
		t.Fatal("content creation defaults changed", created.Position, created.SchemaVersion)
	}
	if !strings.Contains(string(created.Document), "original.txt") || strings.Contains(string(created.Document), "untrusted.txt") {
		t.Fatal("attachment metadata was not obtained from owning library")
	}
	hashDoc := string(created.Document)
	replay, err := store.CreateNote(ctx, "owner", "create-once", body, Author{ID: "actor", Name: "Author"}, context.Context.Err)
	if err != nil || replay.ID != created.ID || string(replay.Document) != hashDoc {
		t.Fatal("creation replay changed document", err)
	}
	query := NoteQuery{KnowledgeID: base.ID, Query: "%_", View: "all", Limit: 40}
	listed, err := store.Notes(ctx, "owner", query)
	if err != nil || listed.Total != 1 || len(listed.Items) != 1 {
		t.Fatal("literal search failed", listed, err)
	}
	batch, err := document.ParseBatch([]byte(`{"expected_revision":0,"request_id":"edit-once","operations":[{"action":"remove","path":[2]},{"action":"remove","path":[1]},{"action":"replace_text","path":[0,0],"start":2,"end":3,"text":"✅"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			result, err := store.EditNote(ctx, "owner", created.ID, batch, Author{ID: "actor", Name: "Author"}, context.Context.Err)
			if err != nil || result.Revision != 1 {
				t.Error("edit replay", result.Revision, err)
			}
		})
	}
	group.Wait()
	current, err := store.GetNote(ctx, "owner", created.ID)
	if err != nil || current.Revision != 1 || current.Excerpt != "中文✅" {
		t.Fatal(current.Revision, current.Excerpt, err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_note_history") != 3 || rows(t, db, "SELECT count(*) FROM thought_note_assets") != 0 || rows(t, db, "SELECT count(*) FROM thought_history_assets") != 2 {
		t.Fatal("history or current assets changed")
	}
	for _, id := range []string{image.ID, attachment.ID} {
		if err := store.Assets.DeleteLibraryFile(ctx, "owner", id, 0); err == nil {
			t.Fatal("historical original became deletable")
		}
	}
	raw, _ := json.Marshal(map[string]any{"knowledge_base_id": base.ID, "expected_revision": 0, "document": json.RawMessage(created.Document)})
	stale, err := document.ParseNote("ThoughtNotePut", raw)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.PutNote(ctx, "owner", created.ID, "stale", stale, Author{}, context.Context.Err)
	if public, ok := err.(*fault.Error); !ok || public.Status != 409 || len(public.Current) == 0 {
		t.Fatal("stale save lost safe current snapshot", err)
	}
}
func TestNoteHistoryFailureRollsBackContentDirectoryAndReferenceOutcomes(t *testing.T) {
	store, db, files := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER synthetic_history_failure BEFORE INSERT ON thought_note_history BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`); err != nil {
		t.Fatal(err)
	}
	body := noteBody(t, base.ID, 0, nil)
	if _, err := store.CreateNote(ctx, "owner", "failing-create", body, Author{}, context.Context.Err); err == nil {
		t.Fatal("failed history append reported success")
	}
	current, err := store.GetKnowledge(ctx, "owner", base.ID)
	if err != nil || current.Revision != 0 || rows(t, db, "SELECT count(*) FROM thought_notes") != 1 || rows(t, files, "SELECT count(*) FROM asset_prepared_pins") != 0 {
		t.Fatal("failed transaction left content or directory change", err)
	}
	if _, err := db.ExecContext(ctx, "DROP TRIGGER synthetic_history_failure"); err != nil {
		t.Fatal(err)
	}
	body.Kind = "multitable"
	created, err := store.CreateDocument(ctx, "owner", "table-create", body, Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	if created.Kind != "multitable" || created.Position != 0 || rows(t, db, "SELECT count(*) FROM thought_data_tables") != 1 || rows(t, db, "SELECT count(*) FROM thought_data_fields") != 4 || rows(t, db, "SELECT count(*) FROM thought_data_changes") != 1 {
		t.Fatal("initial table was not committed with its note")
	}
}
