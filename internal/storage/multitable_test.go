package storage

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

func tableFixture(t *testing.T, store *Store) (Note, multitable.Table) {
	t.Helper()
	base := knowledge(t, store)
	body := noteBody(t, base.ID, base.Revision, nil)
	body.Kind = "multitable"
	note, err := store.CreateNote(context.Background(), "owner", "table-once", body, Author{ID: "actor"}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	state, err := store.TableSnapshot(context.Background(), "owner", note.ID)
	if err != nil || len(state.Tables) != 1 {
		t.Fatal(state, err)
	}
	return note, state.Tables[0]
}

func TestTableMembersHistoricalOriginalsEntityOwnershipAndCSV(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	note, table := tableFixture(t, store)
	file, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "table-original", Filename: "original.txt", MIME: "text/plain", Data: []byte("Synthetic table original"), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	table.Fields = append(table.Fields, multitable.Field{ID: "people", Name: "People", Type: "person", Position: 4, Options: []multitable.Option{}}, multitable.Field{ID: "files", Name: "Original", Type: "attachment", Position: 5, Options: []multitable.Option{}})
	record := multitable.Record{ID: "row", Position: 0, Values: map[string]any{table.Fields[0].ID: "Person", "people": "member", "files": []string{file.ID}}}
	batch := tableBatch(t, 0, multitable.Operation{Op: "table.put", Table: &table}, multitable.Operation{Op: "records.put", TableID: table.ID, Records: []multitable.Record{record}})
	denied := func(context.Context, []string) (map[string]string, error) { return map[string]string{}, nil }
	if _, err := store.ApplyTables(ctx, "owner", note.ID, "denied-member", batch, Author{}, denied); err == nil {
		t.Fatal("inactive person introduced")
	}
	if rows(t, db, "SELECT count(*) FROM thought_data_records") != 0 {
		t.Fatal("denied member persisted")
	}
	calls := 0
	active := func(ctx context.Context, ids []string) (map[string]string, error) {
		calls++
		if len(ids) != 1 || ids[0] != "member" {
			t.Fatal("directory scope", ids)
		}
		return map[string]string{"member": "Member"}, nil
	}
	if _, err := store.ApplyTables(ctx, "owner", note.ID, "person-and-file", batch, Author{}, active); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("missing membership validation")
	}
	page, err := store.TableRecords(ctx, "owner", note.ID, table.ID, multitable.Query{Limit: 10}, active)
	if err != nil || page.People["member"] != "Member" {
		t.Fatal(page, err)
	}
	if _, err := store.TableRecords(ctx, "owner", note.ID, table.ID, multitable.Query{Limit: 10}, nil); err == nil {
		t.Fatal("missing directory returned fake members")
	}
	// Existing inactive people are retained, while the historical original stays pinned.
	record.Values["files"] = []string{}
	record.Values[table.Fields[0].ID] = "Renamed"
	if _, err := store.ApplyTables(ctx, "owner", note.ID, "remove-file", tableBatch(t, 1, multitable.Operation{Op: "records.put", TableID: table.ID, Records: []multitable.Record{record}}), Author{}, nil); err != nil {
		t.Fatal("unchanged inactive member lost", err)
	}
	if err := store.Assets.DeleteLibraryFile(ctx, "owner", file.ID, 0); err == nil {
		t.Fatal("removed table attachment lost historical pin")
	}
	history, err := store.TableHistorical(ctx, "owner", note.ID, 1)
	if err != nil || len(history.AssetIDs()) != 1 {
		t.Fatal("historical original reference", history, err)
	}
	// Newly submitted IDs cannot replace entities owned by another document.
	base, err := store.GetKnowledge(ctx, "owner", note.KnowledgeID)
	if err != nil {
		t.Fatal(err)
	}
	body := noteBody(t, base.ID, base.Revision, nil)
	body.Kind = "multitable"
	other, err := store.CreateNote(ctx, "owner", "other-table", body, Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	otherState, err := store.TableSnapshot(ctx, "owner", other.ID)
	if err != nil {
		t.Fatal(err)
	}
	otherTable := otherState.Tables[0]
	otherTable.Fields = append(otherTable.Fields, multitable.Field{ID: "people", Name: "Stolen field", Type: "text", Position: 4, Options: []multitable.Option{}})
	if _, err := store.ApplyTables(ctx, "owner", other.ID, "steal", tableBatch(t, 0, multitable.Operation{Op: "table.put", Table: &otherTable}), Author{}, nil); err == nil {
		t.Fatal("cross-document field overwritten")
	}
	// CSV import uses stable row IDs, a checkpoint and the same transaction and receipt.
	source := map[string]any{"expected_revision": 2, "csv": "Name\n=SUM(A1)\n中文", "mapping": []string{table.Fields[0].ID}}
	raw, _ := json.Marshal(source)
	csv, err := multitable.DecodeCSVInput(raw)
	if err != nil {
		t.Fatal(err)
	}
	imported, err := store.ImportTableCSV(ctx, "owner", note.ID, table.ID, "csv-once", csv, Author{}, nil)
	if err != nil || imported.Structure.Revision != 3 || len(imported.Records[table.ID]) != 2 {
		t.Fatal(imported, err)
	}
	replayed, err := store.ImportTableCSV(ctx, "owner", note.ID, table.ID, "csv-once", csv, Author{}, nil)
	if err != nil || !multitable.Equal(imported, replayed) {
		t.Fatal("CSV duplicate replay", replayed, err)
	}
	exported, err := store.ExportTableCSV(ctx, "owner", note.ID, table.ID, multitable.Query{Offset: 100, Limit: 1})
	if err != nil || !strings.Contains(string(exported), "'=SUM(A1)") || !strings.Contains(string(exported), "中文") {
		t.Fatal("CSV export must include full filtered data and safe text", string(exported), err)
	}
	historical, err := store.TableHistorical(ctx, "owner", note.ID, 3)
	if err != nil || len(historical.Records[table.ID]) != 3 {
		t.Fatal("CSV checkpoint", historical, err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_data_assets") != 1 {
		t.Fatal("history original retention changed")
	}
}
func tableBatch(t *testing.T, revision int64, operations ...multitable.Operation) multitable.Batch {
	t.Helper()
	raw, err := json.Marshal(multitable.Batch{Expected: jsonio.Integer64(revision), Operations: operations})
	if err != nil {
		t.Fatal(err)
	}
	result, err := multitable.DecodeBatch(raw)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func TestTableAtomicEditsGlobalQueryHistoryAndReplay(t *testing.T) {
	store, db, files := fixture(t)
	ctx := context.Background()
	note, table := tableFixture(t, store)
	table.Fields = append(table.Fields, multitable.Field{ID: "price", Name: "Price", Type: "number", Position: 4, Options: []multitable.Option{}})
	group := table.Fields[1].ID
	table.Views[0].Config.Group = &group
	table.Views[0].Config.Sorts = []multitable.Sort{{FieldID: "price", Direction: "desc"}}
	records := []multitable.Record{}
	for i := 0; i < 8; i++ {
		status := table.Fields[1].Options[i%2].ID
		records = append(records, multitable.Record{ID: string(rune('a' + i)), Position: jsonio.Integer64(i), Values: map[string]any{table.Fields[0].ID: "Literal %_ row", group: status, "price": json.Number(string(rune('1' + i)))}})
	}
	batch := tableBatch(t, 0, multitable.Operation{Op: "table.put", Table: &table}, multitable.Operation{Op: "records.put", TableID: table.ID, Records: records})
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			result, err := store.ApplyTables(ctx, "owner", note.ID, "once", batch, Author{ID: "actor"}, nil)
			if err != nil || result.Structure.Revision != 1 {
				t.Error(result, err)
			}
		})
	}
	wg.Wait()
	if rows(t, db, "SELECT count(*) FROM thought_data_records") != 8 || rows(t, db, "SELECT count(*) FROM thought_data_changes") != 2 {
		t.Fatal("duplicate edits or missing journal")
	}
	query := multitable.Query{View: &table.Views[0].ID, Search: "%_", Offset: 1, Limit: 2}
	page, err := store.TableRecords(ctx, "owner", note.ID, table.ID, query, nil)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 8 || len(page.Items) != 2 || len(page.Groups) != 2 || page.Items[0].ID != "e" || page.Items[1].ID != "c" {
		t.Fatal("sort/filter/pagination/group counts", page)
	}
	if page.Groups[table.Fields[1].Options[0].ID] != 4 {
		t.Fatal("groups counted after pagination", page.Groups)
	}
	query.Search = "%' OR 1=1 --"
	page, err = store.TableRecords(ctx, "owner", note.ID, table.ID, query, nil)
	if err != nil || page.Total != 0 {
		t.Fatal("query escaped input incorrectly", page, err)
	}
	before, err := store.TableHistorical(ctx, "owner", note.ID, 0)
	if err != nil || len(before.Records[table.ID]) != 0 {
		t.Fatal("initial checkpoint", before, err)
	}
	after, err := store.TableHistorical(ctx, "owner", note.ID, 1)
	if err != nil || len(after.Records[table.ID]) != 8 {
		t.Fatal("delta reconstruction", after, err)
	}
	if _, err := store.ApplyTables(ctx, "owner", note.ID, "stale", tableBatch(t, 0, multitable.Operation{Op: "records.delete", TableID: table.ID, IDs: []string{"a"}}), Author{}, nil); err == nil {
		t.Fatal("stale edit accepted")
	}
	result, err := store.RestoreTables(ctx, "owner", note.ID, "restore", 0, 1, Author{ID: "actor"}, nil)
	if err != nil || result.Structure.Revision != 2 {
		t.Fatal(result, err)
	}
	restored, err := store.TableSnapshot(ctx, "owner", note.ID)
	if err != nil || len(restored.Records[table.ID]) != 0 {
		t.Fatal("restore lost state", restored, err)
	}
	if replayed, err := store.RestoreTables(ctx, "owner", note.ID, "restore", 0, 1, Author{}, nil); err != nil || replayed.Structure.Revision != 2 {
		t.Fatal("restore replay", replayed, err)
	}
	history, err := store.TableHistory(ctx, "owner", note.ID, 0)
	if err != nil || len(history) != 3 || history[0].Revision != 2 {
		t.Fatal(history, err)
	}
	if _, err := store.TableHistorical(ctx, "foreign", note.ID, 1); err == nil {
		t.Fatal("cross-owner history")
	}
	if rows(t, files, "SELECT count(*) FROM asset_reference_sets") != 3 {
		t.Fatal("table edit lost note reference projection")
	}
	// A failure in the journal must roll back the data, revision and receipt.
	if _, err := db.Exec("CREATE TRIGGER fail_table_journal BEFORE INSERT ON thought_data_changes BEGIN SELECT RAISE(ABORT,'injected'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyTables(ctx, "owner", note.ID, "rollback", tableBatch(t, 2, multitable.Operation{Op: "records.put", TableID: table.ID, Records: records[:1]}), Author{}, nil); err == nil {
		t.Fatal("journal failure ignored")
	}
	current, err := store.GetNote(ctx, "owner", note.ID)
	if err != nil || current.Revision != 2 || rows(t, db, "SELECT count(*) FROM thought_data_records") != 0 {
		t.Fatal("partial mutation", current, err)
	}
	list, err := store.Notes(ctx, "owner", NoteQuery{KnowledgeID: note.KnowledgeID, Query: "row", Limit: 40})
	if err != nil || strings.Contains(current.Excerpt, "Literal") || len(list.Items) != 0 {
		t.Fatal("restore search text stale", list, err)
	}
}

func TestTableAssetRetentionRequiresTheSameNoteAndAsset(t *testing.T) {
	store, db, _ := fixture(t)
	note, table := tableFixture(t, store)
	upload := func(key string) string {
		t.Helper()
		asset, err := store.Assets.UploadLibrary(t.Context(), "owner", assets.Upload{RequestID: key, Filename: key + ".txt", MIME: "text/plain", Data: []byte(key), MaxBytes: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		return asset.ID
	}
	first, second := upload("first-file"), upload("second-file")
	table.Fields = append(table.Fields, multitable.Field{ID: "files", Name: "Attachment", Type: "attachment", Position: 4, Options: []multitable.Option{}})
	write := func(request, file string, revision int64) error {
		t.Helper()
		record := multitable.Record{ID: "row", Values: map[string]any{table.Fields[0].ID: request, "files": []string{file}}}
		batch := tableBatch(t, revision, multitable.Operation{Op: "table.put", Table: &table}, multitable.Operation{Op: "records.put", TableID: table.ID, Records: []multitable.Record{record}})
		_, err := store.ApplyTables(t.Context(), "owner", note.ID, request, batch, Author{}, nil)
		return err
	}
	if err := write("first", first, 0); err != nil {
		t.Fatal(err)
	}
	// The asset exists under another note and this note already has another asset.
	if _, err := db.Exec("INSERT INTO thought_data_assets(note_id,asset_id) SELECT id,? FROM thought_notes WHERE is_home=1", second); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TRIGGER ignore_link BEFORE INSERT ON thought_data_assets BEGIN SELECT RAISE(IGNORE); END"); err != nil {
		t.Fatal(err)
	}
	if err := write("same", first, 1); err != nil {
		t.Fatal("already retained link rejected", err)
	}
	if err := write("changed", second, 2); err == nil || rows(t, db, "SELECT count(*) FROM thought_data_changes WHERE revision=3") != 0 {
		t.Fatal("a different link masked a missing attachment", err)
	}
	if _, err := db.Exec("DROP TRIGGER ignore_link"); err != nil {
		t.Fatal(err)
	}
	if err := write("changed", second, 2); err != nil || rows(t, db, "SELECT count(*) FROM thought_data_assets") != 3 {
		t.Fatal("retry did not retain both attachments", err)
	}
}
