package storage

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

func TestDuplicateTreeRemapsReferencesAndPreservesTableHistory(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	root, err := store.CreateNote(ctx, "owner", "copy-root", noteBody(t, base.ID, 0, nil), Author{ID: "author"}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	childBody := noteBody(t, base.ID, 1, nil)
	childBody.Kind = "multitable"
	childBody.ParentID = &root.ID
	child, err := store.CreateNote(ctx, "owner", "copy-child", childBody, Author{ID: "author"}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	original, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "copy-original", Filename: "historical.txt", MIME: "text/plain", Data: []byte("Historical table original"), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	state, err := store.TableSnapshot(ctx, "owner", child.ID)
	if err != nil {
		t.Fatal(err)
	}
	table := state.Tables[0]
	table.Fields = append(table.Fields, multitable.Field{ID: "files", Name: "File", Type: "attachment", Position: 4, Options: []multitable.Option{}}, multitable.Field{ID: "linked", Name: "References", Type: "note", Position: 5, Options: []multitable.Option{}})
	record := multitable.Record{ID: "source-record", Position: 0, Values: map[string]any{table.Fields[0].ID: "Copied data", "files": []string{original.ID}, "linked": []string{root.ID, child.ID}}}
	if _, err := store.ApplyTables(ctx, "owner", child.ID, "copy-seed", tableBatch(t, 0, multitable.Operation{Op: "table.put", Table: &table}, multitable.Operation{Op: "records.put", TableID: table.ID, Records: []multitable.Record{record}}), Author{ID: "author"}, nil); err != nil {
		t.Fatal(err)
	}
	table.Fields = append(table.Fields[:4], table.Fields[5:]...)
	if _, err := store.ApplyTables(ctx, "owner", child.ID, "remove-historical-field", tableBatch(t, 1, multitable.Operation{Op: "table.put", Table: &table}), Author{ID: "author"}, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"knowledge_base_id": base.ID, "expected_revision": 0, "document": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "documentCard", "attrs": map[string]any{"noteId": child.ID}}, map[string]any{"type": "multitableView", "attrs": map[string]any{"noteId": child.ID, "tableId": table.ID, "viewId": table.Views[0].ID}}}}})
	edited, err := document.ParseNote("ThoughtNotePut", raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PutNote(ctx, "owner", root.ID, "embed-child", edited, Author{}, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.CopySnapshot(ctx, "owner", root.ID, true)
	if err != nil || len(snapshot.Revisions) != 2 || snapshot.Revisions[child.ID] != 2 {
		t.Fatal(snapshot, err)
	}
	raw, _ = json.Marshal(map[string]any{"knowledge_base_id": base.ID, "subtree": true, "source_knowledge_revision": snapshot.KnowledgeRevision, "expected_knowledge_revision": snapshot.KnowledgeRevision, "expected_revisions": snapshot.Revisions})
	body, err := knowledgetools.DecodeDuplicate(raw)
	if err != nil {
		t.Fatal(err)
	}
	copied, err := store.Duplicate(ctx, "owner", root.ID, "copy-once", body, Author{ID: "copier"})
	if err != nil || len(copied.Notes) != 2 {
		t.Fatal(copied, err)
	}
	replayed, err := store.Duplicate(ctx, "owner", root.ID, "copy-once", body, Author{})
	if err != nil || !multitable.Equal(replayed, copied) {
		t.Fatal("copy replay duplicated tree", replayed, err)
	}
	newRoot, err := store.GetNote(ctx, "owner", copied.Root)
	if err != nil || !strings.HasSuffix(newRoot.Title, "（副本）") {
		t.Fatal(newRoot, err)
	}
	newChild, err := store.GetNote(ctx, "owner", copied.Notes[1])
	if err != nil || newChild.ParentID == nil || *newChild.ParentID != newRoot.ID || newChild.Revision != 2 {
		t.Fatal("copied hierarchy/revision", newChild, err)
	}
	newState, err := store.TableSnapshot(ctx, "owner", newChild.ID)
	if err != nil {
		t.Fatal(err)
	}
	newTable := newState.Tables[0]
	if newTable.ID == table.ID || strings.Contains(string(newRoot.Document), child.ID) || !strings.Contains(string(newRoot.Document), newTable.ID) || !strings.Contains(string(newRoot.Document), newChild.ID) {
		t.Fatal("document embeds did not follow independent table copy", string(newRoot.Document))
	}
	row := newState.Records[newTable.ID][0]
	var referenceID string
	for _, field := range newTable.Fields {
		if field.Type == "note" {
			referenceID = field.ID
		}
	}
	if !multitable.Equal(row.Values[referenceID], []string{newRoot.ID, newChild.ID}) {
		t.Fatal("table references did not follow copied tree", row)
	}
	prior, err := store.TableHistorical(ctx, "owner", newChild.ID, 1)
	if err != nil || len(prior.AssetIDs()) != 1 || prior.AssetIDs()[0] != original.ID {
		t.Fatal("removed-field original lost from copied history", prior, err)
	}
	history, err := store.TableHistory(ctx, "owner", newChild.ID, 0)
	if err != nil || len(history) != 3 || history[0].Author == nil || *history[0].Author != "author" {
		t.Fatal("copied data history lost authors/revisions", history, err)
	}
	sourceHistory, err := store.TableHistory(ctx, "owner", child.ID, 0)
	if err != nil || history[0].Created != sourceHistory[0].Created {
		t.Fatal("copied data history timestamp changed", err)
	}
	if err := store.Assets.DeleteLibraryFile(ctx, "owner", original.ID, 0); err == nil {
		t.Fatal("copy lost historical original protection")
	}
	if _, err := store.Duplicate(ctx, "owner", root.ID, "stale-copy", body, Author{}); err == nil {
		t.Fatal("source and destination CAS ignored")
	}
	if _, err := store.CopySnapshot(ctx, "owner", base.HomeID, true); err == nil {
		t.Fatal("home was copyable")
	}
	if rows(t, db, "SELECT count(*) FROM thought_data_assets") != 2 {
		t.Fatal("both histories must retain removed-field original")
	}
	search, err := store.Search(ctx, "owner", knowledgetools.Criteria{Query: "Copied data"}, 0, 40)
	if err != nil || search.Total != 2 {
		t.Fatal("independent copied table missing from search", search, err)
	}
}

func TestDuplicateRollbackRetryAndPerDocumentSourceGuard(t *testing.T) {
	store, db, files := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	image, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "rollback-original", Filename: "original.svg", MIME: "image/svg+xml", Data: []byte(`<svg width="10" height="10"><rect width="10" height="10" fill="blue"/></svg>`), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	rootBody := noteBody(t, base.ID, 0, map[string]any{"type": "doc", "content": []any{map[string]any{"type": "image", "attrs": map[string]any{"assetId": image.ID}}}})
	root, err := store.CreateNote(ctx, "owner", "rollback-root", rootBody, Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	childBody := noteBody(t, base.ID, 1, nil)
	childBody.ParentID = &root.ID
	childBody.Title = "Injected failure child"
	if _, err := store.CreateNote(ctx, "owner", "rollback-child", childBody, Author{}, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	makeBody := func(snapshot DuplicateSnapshot) knowledgetools.DuplicateInput {
		raw, _ := json.Marshal(map[string]any{"knowledge_base_id": base.ID, "subtree": true, "source_knowledge_revision": snapshot.KnowledgeRevision, "expected_knowledge_revision": snapshot.KnowledgeRevision, "expected_revisions": snapshot.Revisions})
		body, err := knowledgetools.DecodeDuplicate(raw)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	snapshot, err := store.CopySnapshot(ctx, "owner", root.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	body := makeBody(snapshot)
	if _, err := db.Exec("CREATE TRIGGER fail_copy_child_history BEFORE INSERT ON thought_note_history WHEN NEW.title='Injected failure child' BEGIN SELECT RAISE(ABORT,'injected'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Duplicate(ctx, "owner", root.ID, "rollback-copy-once", body, Author{}); err == nil {
		t.Fatal("copy history failure ignored")
	}
	current, err := store.GetKnowledge(ctx, "owner", base.ID)
	if err != nil || current.Revision != 2 || rows(t, db, "SELECT count(*) FROM thought_notes") != 3 || rows(t, files, "SELECT count(*) FROM asset_prepared_pins") != 0 {
		t.Fatal("copy partially committed or leaked preparations", current, err)
	}
	if _, err := db.Exec("DROP TRIGGER fail_copy_child_history"); err != nil {
		t.Fatal(err)
	}
	copied, err := store.Duplicate(ctx, "owner", root.ID, "rollback-copy-once", body, Author{})
	if err != nil || len(copied.Notes) != 2 {
		t.Fatal("same operation could not retry a confirmed rollback", copied, err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_notes") != 5 {
		t.Fatal("retry duplicated partial copies")
	}
	snapshot, err = store.CopySnapshot(ctx, "owner", root.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	body = makeBody(snapshot)
	raw, _ := json.Marshal(map[string]any{"knowledge_base_id": base.ID, "expected_revision": 0, "title": "Changed source", "document": json.RawMessage(root.Document)})
	edit, err := document.ParseNote("ThoughtNotePut", raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PutNote(ctx, "owner", root.ID, "change-source", edit, Author{}, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	current, err = store.GetKnowledge(ctx, "owner", base.ID)
	if err != nil || current.Revision != snapshot.KnowledgeRevision {
		t.Fatal("test requires unchanged knowledge revision", current, err)
	}
	if _, err := store.Duplicate(ctx, "owner", root.ID, "stale-doc-version", body, Author{}); err == nil {
		t.Fatal("copy checked only source directory and missed edited note")
	}
}
