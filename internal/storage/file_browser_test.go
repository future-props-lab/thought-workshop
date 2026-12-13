package storage

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

func browserImage(t *testing.T, s *Store, owner, name string) string {
	t.Helper()
	image, err := s.Assets.UploadLibrary(t.Context(), owner, assets.Upload{RequestID: name, Filename: name + ".svg", MIME: "image/svg+xml", Data: []byte(`<svg width="10" height="10"><rect width="10" height="10" fill="blue"/></svg>`), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return image.ID
}

func assertBrowserIDs(t *testing.T, s *Store, id string, want ...string) {
	t.Helper()
	got, err := s.FileProjectReferences(t.Context(), "owner", id)
	slices.Sort(want)
	if err != nil || got == nil || !slices.Equal(got, want) {
		t.Fatalf("references %v want %v: %v", got, want, err)
	}
}

func TestFileProjectReferencesActivityAndRevision(t *testing.T) {
	s, db, _ := fixture(t)
	ctx := t.Context()
	base := knowledge(t, s)
	assertBrowserIDs(t, s, base.ID)
	cover := browserImage(t, s, "owner", "cover")
	home := browserImage(t, s, "owner", "home")
	image := browserImage(t, s, "owner", "image")
	draft := browserImage(t, s, "owner", "draft")
	raw, _ := json.Marshal(map[string]any{"title": base.Title, "cover_asset_id": cover, "expected_revision": base.Revision})
	body, err := document.ParseKnowledge(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	base, err = s.PutKnowledge(ctx, "owner", base.ID, "cover", body, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	doc := func(id string) any {
		return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "image", "attrs": map[string]any{"assetId": id}}}}
	}
	update := func(id string, revision int64, content any) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"knowledge_base_id": base.ID, "expected_revision": revision, "document": content})
		body, err := document.ParseNote("ThoughtNotePut", raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.PutNote(ctx, "owner", id, "update-"+id, body, Author{}, context.Context.Err); err != nil {
			t.Fatal(err)
		}
	}
	update(base.HomeID, 0, doc(home))
	base, err = s.GetKnowledge(ctx, "owner", base.ID)
	if err != nil {
		t.Fatal(err)
	}
	note, err := s.CreateNote(ctx, "owner", "new-note", noteBody(t, base.ID, base.Revision, doc(image)), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO thought_community_uploads(note_id,asset_id,user_id) VALUES(?,?,?)", note.ID, draft, "owner"); err != nil {
		t.Fatal(err)
	}
	assertBrowserIDs(t, s, base.ID, cover, home, image)
	if got, err := s.FileProjectReferences(ctx, "other", base.ID); err == nil || got != nil {
		t.Fatal("leaked another owner's project")
	}
	transition := func(action string) {
		t.Helper()
		current, err := s.GetKnowledge(ctx, "owner", base.ID)
		if err != nil {
			t.Fatal(err)
		}
		note, err = s.TransitionNote(ctx, "owner", note.ID, "note-"+action, note.Revision, current.Revision, action, false, context.Context.Err)
		if err != nil {
			t.Fatal(err)
		}
	}
	transition("trash")
	assertBrowserIDs(t, s, base.ID, cover, home)
	transition("restore")
	assertBrowserIDs(t, s, base.ID, cover, home, image)
	// Old contents remain pinned after replacement; they are not current references.
	update(note.ID, note.Revision, doc(home))
	if err = s.Assets.DeleteLibraryFile(ctx, "owner", image, 0); err == nil {
		t.Fatal("missing historical pin")
	}
	assertBrowserIDs(t, s, base.ID, cover, home)
	base, err = s.GetKnowledge(ctx, "owner", base.ID)
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := s.TransitionKnowledge(ctx, "owner", base.ID, "trash-base", base.Revision, false, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.FileProjectReferences(ctx, "owner", base.ID); err == nil || got != nil {
		t.Fatal("deleted knowledge base was visible")
	}
	if _, err = s.TransitionKnowledge(ctx, "owner", base.ID, "restore-base", deleted.Revision, true, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	assertBrowserIDs(t, s, base.ID, cover, home)
}

func TestFileProjectReferencesCurrentTableOnly(t *testing.T) {
	s, db, _ := fixture(t)
	note, table := tableFixture(t, s)
	id := browserImage(t, s, "owner", "cell")
	table.Fields = append(table.Fields, multitable.Field{ID: "file", Name: "Attachment", Type: "attachment", Position: 5, Options: []multitable.Option{}})
	row := multitable.Record{ID: "row", Values: map[string]any{"file": []string{id}}}
	put := multitable.Operation{Op: "records.put", TableID: table.ID, Records: []multitable.Record{row}}
	batch := tableBatch(t, 0, multitable.Operation{Op: "table.put", Table: &table}, put)
	if _, err := s.ApplyTables(t.Context(), "owner", note.ID, "insert", batch, Author{}, nil); err != nil {
		t.Fatal(err)
	}
	assertBrowserIDs(t, s, note.KnowledgeID, id)
	row.Values["file"] = []string{}
	if _, err := s.ApplyTables(t.Context(), "owner", note.ID, "clear", tableBatch(t, 1, put), Author{}, nil); err != nil {
		t.Fatal(err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_data_assets") != 1 {
		t.Fatal("test needs the historical table pin")
	}
	assertBrowserIDs(t, s, note.KnowledgeID)
	if _, err := db.Exec("DELETE FROM thought_data_tables WHERE note_id=?", note.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.FileProjectReferences(t.Context(), "owner", note.KnowledgeID); err == nil || got != nil {
		t.Fatal("missing table silently read as empty")
	}
}

func TestFileProjectReferencesStoredDocuments(t *testing.T) {
	s, db, _ := fixture(t)
	base := knowledge(t, s)
	id := browserImage(t, s, "owner", "current")
	other := browserImage(t, s, "other", "private")
	set := func(raw string) {
		t.Helper()
		if _, err := db.Exec("UPDATE thought_notes SET document=? WHERE id=?", raw, base.HomeID); err != nil {
			t.Fatal(err)
		}
	}
	set(`{"type":"doc","content":[{"type":"futureNode","attrs":{"assetId":"ghost","src":"/v1/files/ghost/content"}},{"type":"canvas","attrs":{"scene":{"elements":[{"kind":"image","assetId":"` + id + `"}]}}}]}`)
	assertBrowserIDs(t, s, base.ID, id)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := s.FileProjectReferences(ctx, "owner", base.ID); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatal("cancelled request returned references", err)
	}
	for _, raw := range []string{`{`, `{}`, `{"type":"doc","content":"invalid"}`, `{"type":"doc","content":[{"type":"image","attrs":{"assetId":"` + other + `"}}]}`} {
		set(raw)
		if got, err := s.FileProjectReferences(t.Context(), "owner", base.ID); err == nil || got != nil {
			t.Fatal("invalid or foreign reference returned a list")
		}
	}
}
