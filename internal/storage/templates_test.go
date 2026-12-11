package storage

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

func TestTemplateCopyIsAtomicIndependentAndRetainsOriginals(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	image, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "template-image", Filename: "original.svg", MIME: "image/svg+xml", Data: []byte(`<svg width="10" height="10"><rect width="10" height="10" fill="red"/></svg>`), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"name": "  Template  ", "document": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "image", "attrs": map[string]any{"assetId": image.ID}}}}, "tags": []string{" tag ", "tag"}})
	body, err := knowledgetools.DecodeTemplate(raw, false)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	ids := make(chan string, 10)
	for range 10 {
		wg.Go(func() {
			template, err := store.SaveTemplate(ctx, "owner", "", "template-once", body)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- template.ID
		})
	}
	wg.Wait()
	close(ids)
	id := ""
	for next := range ids {
		if id != "" && id != next {
			t.Fatal("duplicate template")
		}
		id = next
	}
	listed, err := store.Templates(ctx, "owner")
	if err != nil || len(listed) != 1 || listed[0].Name != "Template" || listed[0].Schema != 3 {
		t.Fatal(listed, err)
	}
	foreign, err := store.Templates(ctx, "foreign")
	if err != nil || len(foreign) != 0 {
		t.Fatal("cross-account template listing", foreign, err)
	}
	raw, _ = json.Marshal(map[string]any{"knowledge_base_id": base.ID, "expected_knowledge_revision": 0, "expected_revision": 0, "title": "Applied"})
	apply, err := knowledgetools.DecodeTemplateApply(raw)
	if err != nil {
		t.Fatal(err)
	}
	note, err := store.ApplyTemplate(ctx, "owner", id, "apply-once", apply, Author{ID: "actor"})
	if err != nil || note.Revision != 0 || note.Title != "Applied" {
		t.Fatal(note, err)
	}
	replayed, err := store.ApplyTemplate(ctx, "owner", id, "apply-once", apply, Author{})
	if err != nil || replayed.ID != note.ID {
		t.Fatal("application replay", replayed, err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_note_history") != 2 {
		t.Fatal("application did not append exactly one new history")
	}
	if _, err := store.ApplyTemplate(ctx, "owner", id, "stale-directory", apply, Author{}); err == nil {
		t.Fatal("stale destination library CAS ignored")
	}
	if err := store.DeleteTemplate(ctx, "owner", id, "delete-template", 0); err != nil {
		t.Fatal(err)
	}
	if err := store.Assets.DeleteLibraryFile(ctx, "owner", image.ID, 0); err == nil {
		t.Fatal("deleting template released independent copy's original")
	}
	if _, err := store.GetNote(ctx, "owner", note.ID); err != nil {
		t.Fatal("deleting template damaged applied note", err)
	}
}

func TestMultitableTemplateCopiesOwnedEntitiesAndRollsBackHistoryFailure(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	source, table := tableFixture(t, store)
	record := multitable.Record{ID: "original-row", Position: 0, Values: map[string]any{table.Fields[0].ID: "Original"}}
	if _, err := store.ApplyTables(ctx, "owner", source.ID, "seed", tableBatch(t, 0, multitable.Operation{Op: "records.put", TableID: table.ID, Records: []multitable.Record{record}}), Author{}, nil); err != nil {
		t.Fatal(err)
	}
	state, err := store.TableSnapshot(ctx, "owner", source.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"name": "Table template", "kind": "multitable", "multitable": state, "document": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph"}}}})
	body, err := knowledgetools.DecodeTemplate(raw, false)
	if err != nil {
		t.Fatal(err)
	}
	template, err := store.SaveTemplate(ctx, "owner", "", "table-template", body)
	if err != nil {
		t.Fatal(err)
	}
	record.Values[table.Fields[0].ID] = "Source changed"
	if _, err := store.ApplyTables(ctx, "owner", source.ID, "change-source", tableBatch(t, 1, multitable.Operation{Op: "records.put", TableID: table.ID, Records: []multitable.Record{record}}), Author{}, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(map[string]any{"knowledge_base_id": source.KnowledgeID, "expected_knowledge_revision": 1, "expected_revision": 0, "title": "Applied table"})
	apply, err := knowledgetools.DecodeTemplateApply(raw)
	if err != nil {
		t.Fatal(err)
	}
	copied, err := store.ApplyTemplate(ctx, "owner", template.ID, "copy-table", apply, Author{})
	if err != nil {
		t.Fatal(err)
	}
	data, err := store.TableSnapshot(ctx, "owner", copied.ID)
	if err != nil || len(data.Tables) != 1 {
		t.Fatal(data, err)
	}
	newTable := data.Tables[0]
	if newTable.ID == table.ID || newTable.Fields[0].ID == table.Fields[0].ID || data.Records[newTable.ID][0].ID == record.ID || data.Records[newTable.ID][0].Values[newTable.Fields[0].ID] != "Original" {
		t.Fatal("applied table reused source entities or mutable content", data)
	}
	checkpoint, err := store.TableHistorical(ctx, "owner", copied.ID, 0)
	if err != nil || !multitable.Equal(checkpoint, data) {
		t.Fatal("new table did not start its own checkpoint", checkpoint, err)
	}
	// Inject the last write so entities and directory reservation must roll back.
	beforeNotes := rows(t, db, "SELECT count(*) FROM thought_notes")
	beforeTables := rows(t, db, "SELECT count(*) FROM thought_data_tables")
	if _, err := db.Exec("CREATE TRIGGER fail_template_history BEFORE INSERT ON thought_note_history BEGIN SELECT RAISE(ABORT,'injected'); END"); err != nil {
		t.Fatal(err)
	}
	apply.KnowledgeRevision = 2
	if _, err := store.ApplyTemplate(ctx, "owner", template.ID, "failure", apply, Author{}); err == nil {
		t.Fatal("history failure ignored")
	}
	current, err := store.GetKnowledge(ctx, "owner", source.KnowledgeID)
	if err != nil || current.Revision != 2 || rows(t, db, "SELECT count(*) FROM thought_notes") != beforeNotes || rows(t, db, "SELECT count(*) FROM thought_data_tables") != beforeTables {
		t.Fatal("partial applied template", current, err)
	}
}
