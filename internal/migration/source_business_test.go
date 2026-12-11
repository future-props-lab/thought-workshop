package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
	"github.com/future-props-lab/thought-workshop/internal/schema"
)

func sourceSQL(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	if _, e := db.Exec(q, args...); e != nil {
		t.Fatal(e)
	}
}
func sourceDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	dir, e := filepath.EvalSymlinks(filepath.Dir(path))
	if e != nil {
		t.Fatal(e)
	}
	os.Chmod(dir, 0700)
	path = filepath.Join(dir, filepath.Base(path))
	db, e := sqlite.Create(context.Background(), path)
	if e != nil {
		t.Fatal(e)
	}
	if e = sqlite.Apply(context.Background(), db, "thought", schema.Registries()["thought"][:sourceLedgerLength]); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// Required unrelated columns get neutral synthetic values. These are real
// frozen-schema rows, not an oracle for all HTTP/Pydantic validation rules.
func sourceRow(t *testing.T, db *sql.DB, table string, values map[string]any) {
	t.Helper()
	rows, e := db.Query("PRAGMA table_info(" + quote(table) + ")")
	if e != nil {
		t.Fatal(e)
	}
	cols := []string{}
	args := []any{}
	for rows.Next() {
		var cid, nn, pk int
		var name, kind string
		var def any
		if rows.Scan(&cid, &name, &kind, &nn, &def, &pk) != nil {
			t.Fatal("columns")
		}
		v, ok := values[name]
		if !ok && (nn == 0 || def != nil) {
			continue
		}
		if !ok {
			switch kind {
			case "INTEGER", "BOOLEAN":
				v = 0
			case "JSON":
				v = "{}"
			default:
				v = "synthetic"
				if name == "state" {
					v = "staging"
				}
				if name == "state" {
					switch table {
					case "video_asset_intakes", "video_motion_handoffs":
						v = "pending"
					case "video_import_batches":
						v = "staging"
					case "video_segment_deliveries":
						v = "preparing"
					case "video_reference_mutations":
						v = "prepared"
					}
				}
			}
		}
		cols = append(cols, quote(name))
		args = append(args, v)
	}
	rows.Close()
	sourceSQL(t, db, "INSERT INTO "+quote(table)+"("+strings.Join(cols, ",")+") VALUES("+strings.TrimSuffix(strings.Repeat("?,", len(cols)), ",")+")", args...)
}
func sourceEvidence(t *testing.T, path string) sourcebusiness.FileEvidence {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return sourcebusiness.FileEvidence{Path: path, Bytes: int64(len(b)), SHA256: hashString(b)}
}
func sourceFixture(t *testing.T) (sourcebusiness.Request, *sql.DB) {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	source := filepath.Join(root, "frozen")
	scratch := filepath.Join(root, "scratch")
	os.Mkdir(source, 0700)
	os.Mkdir(scratch, 0700)
	path := filepath.Join(source, filepath.FromSlash(SourceBusinessPath))
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	db := sourceDB(t, path)
	return sourcebusiness.Request{SnapshotRoot: source, Database: sourcebusiness.FileEvidence{Path: path}, Manifest: sourcebusiness.FileEvidence{Path: filepath.Join(root, "manifest.json")}, TempDir: scratch}, db
}
func freezeFixture(t *testing.T, q sourcebusiness.Request, db *sql.DB) sourcebusiness.Request {
	t.Helper()
	if e := db.Close(); e != nil {
		t.Fatal(e)
	}
	os.Chmod(q.Database.Path, 0400)
	q.Database = sourceEvidence(t, q.Database.Path)
	b, _ := json.Marshal(map[string]any{"files": map[string]any{SourceBusinessPath: map[string]any{"bytes": q.Database.Bytes, "sha256": q.Database.SHA256, "mode": 0400}}, "symlinks": map[string]string{}})
	if e := os.WriteFile(q.Manifest.Path, b, 0600); e != nil {
		t.Fatal(e)
	}
	q.Manifest = sourceEvidence(t, q.Manifest.Path)
	return q
}

func rawJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
func thoughtNotes(t *testing.T, db *sql.DB) {
	for _, suffix := range []string{"a", "b"} {
		sourceRow(t, db, "thought_knowledge_bases", map[string]any{"id": "book-" + suffix, "owner_user_id": "owner-" + suffix})
		sourceRow(t, db, "thought_notes", map[string]any{"id": "note-" + suffix, "owner_user_id": "owner-" + suffix, "knowledge_base_id": "book-" + suffix, "document": `{"type":"doc","content":[]}`, "tags": "[]"})
	}
}
func tableSnapshot(t *testing.T, asset, kind string) multitable.Snapshot {
	t.Helper()
	raw := `{"tables":[{"id":"table-a","name":"History","position":0,"views":[{"id":"grid-a","name":"Grid","position":0}],"fields":[{"id":"field-a","name":"Files","position":0,"type":"` + kind + `"}]}],"records":{"table-a":[{"id":"record-a","position":0,"values":{"field-a":["` + asset + `"]}}]}}`
	s, err := multitable.DecodeSnapshot([]byte(raw))
	if err != nil {
		t.Fatal(err, raw)
	}
	return s
}
func tableJournal(t *testing.T, db *sql.DB, before, after multitable.Snapshot, revision int, checkpoint bool) {
	t.Helper()
	changes, err := multitable.Changes(before, after)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]any{"id": fmt.Sprint("change-", revision), "note_id": "note-a", "revision": revision, "changes": rawJSON(t, changes)}
	if checkpoint {
		values["checkpoint"] = rawJSON(t, after)
	}
	sourceRow(t, db, "thought_data_changes", values)
}
func completeThoughtRows(t *testing.T, db *sql.DB) {
	thoughtNotes(t, db)
	sourceSQL(t, db, `UPDATE thought_notes SET document=? WHERE id='note-a'`, `{"type":"doc","content":[{"type":"image","attrs":{"assetId":"image-current"}},{"type":"attachment","attrs":{"assetId":"file-current"}},{"type":"documentReference","attrs":{"noteId":"note-a"}},{"type":"canvas","attrs":{"scene":{"elements":[{"kind":"image","assetId":"canvas-current"}]}}}]}`)
	for _, id := range []string{"image-current", "file-current", "canvas-current"} {
		sourceRow(t, db, "thought_note_assets", map[string]any{"note_id": "note-a", "asset_id": id})
	}
	sourceRow(t, db, "thought_note_history", map[string]any{"id": "history-a", "note_id": "note-a", "document": `{"type":"doc","content":[{"type":"image","attrs":{"assetId":"image-history"}}]}`, "tags": "[]"})
	sourceRow(t, db, "thought_history_assets", map[string]any{"history_id": "history-a", "asset_id": "image-history"})
	sourceRow(t, db, "thought_checkpoints", map[string]any{"id": "checkpoint-a", "note_id": "note-a", "history_id": "history-a"})
	sourceRow(t, db, "thought_templates", map[string]any{"id": "template-a", "owner_user_id": "owner-a", "document": `{"type":"doc","content":[{"type":"attachment","attrs":{"assetId":"template-file"}}]}`, "tags": "[]"})
	sourceRow(t, db, "thought_template_assets", map[string]any{"template_id": "template-a", "asset_id": "template-file"})
	// The current field is text. Its former file value must survive by reading
	// the historical field type, never by treating today's arbitrary text as IDs.
	empty := multitable.Snapshot{Tables: []multitable.Table{}, Records: map[string][]multitable.Record{}}
	old := tableSnapshot(t, "historical-table-file", "attachment")
	current := tableSnapshot(t, "ordinary-text", "text")
	tableJournal(t, db, empty, old, 1, true)
	tableJournal(t, db, old, current, 3, false)
	sourceRow(t, db, "thought_data_assets", map[string]any{"note_id": "note-a", "asset_id": "historical-table-file"})
	sourceRow(t, db, "thought_data_tables", map[string]any{"id": "table-a", "note_id": "note-a", "groups": "[]"})
	sourceRow(t, db, "thought_data_fields", map[string]any{"id": "field-a", "table_id": "table-a", "type": "text", "options": "[]"})
	sourceRow(t, db, "thought_data_records", map[string]any{"id": "record-a", "table_id": "table-a", "values": `{"field-a":["ordinary-text"]}`})
	sourceRow(t, db, "thought_publications", map[string]any{"id": "publication-a", "owner_user_id": "owner-a", "knowledge_base_id": "book-a", "publisher_id": "member-a", "editable_platform_roles": "[]"})
	sourceRow(t, db, "thought_published_articles", map[string]any{"publication_id": "publication-a", "note_id": "note-a"})
	sourceRow(t, db, "thought_article_members", map[string]any{"publication_id": "publication-a", "note_id": "note-a", "user_id": "member-b"})
	sourceRow(t, db, "thought_sync_bindings", map[string]any{"id": "binding-a", "owner_user_id": "owner-a", "note_id": "note-a", "connection_id": "connection-a"})
	sourceRow(t, db, "thought_sync_tasks", map[string]any{"id": "sync-a", "owner_user_id": "owner-a", "note_id": "note-a", "binding_id": "binding-a", "connection_id": "connection-a", "status": "cancelled", "content": `{"asset_ids":["sync-file"],"nodes":[]}`, "checkpoint": `{"intent_id":"remote-intent","staging":"stage-a","images":{"private-token":"checkpoint-file"}}`})
	sourceRow(t, db, "thought_sync_steps", map[string]any{"id": "step-a", "task_id": "sync-a", "result": `{"id":"remote-block-not-asset"}`})
	sourceRow(t, db, "thought_sync_assets", map[string]any{"task_id": "sync-a", "asset_id": "sync-file"})
	sourceRow(t, db, "thought_reference_mutations", map[string]any{"owner_user_id": "owner-a", "request_id": "mutation-a", "change": `{"resource_kind":"note","resource_id":"deleted-note","asset_ids":["retained-history"]}`, "authority": "private-proof", "asset_intent_id": "asset-intent"})
	sourceRow(t, db, "thought_archive_imports", map[string]any{"owner_user_id": "owner-a", "batch_id": "batch-a", "result": `{"note_ids":["deleted-note"],"knowledge_base_ids":["book-a"]}`})
	sourceRow(t, db, "thought_official_sources", map[string]any{"owner_user_id": "owner-a", "note_id": "note-a"})
	sourceSQL(t, db, `CREATE TABLE future_history(owner_user_id TEXT, payload TEXT); INSERT INTO future_history VALUES('owner-b','private-future-row')`)
}
func collectThought(t *testing.T, db *sql.DB) (SourceBusinessSummary, []SourceBusinessFact) {
	t.Helper()
	facts := []SourceBusinessFact{}
	s, err := selectSourceBusiness(context.Background(), db, "owner-a", func(f SourceBusinessFact) error { facts = append(facts, f); return nil })
	if err != nil {
		t.Fatal(err)
	}
	return s, facts
}
func TestSourceBusinessPreservesDocumentTableAndExternalHistory(t *testing.T) {
	q, db := sourceFixture(t)
	completeThoughtRows(t, db)
	s, facts := collectThought(t, db)
	if !s.DatabaseReferencesComplete || s.SourceAttested || s.BundleComplete || s.ArchiveTables["future_history"] != 1 {
		t.Fatalf("coverage: %+v", s)
	}
	got := map[string]SourceBusinessFact{}
	for _, f := range facts {
		if f.OwnerID != "owner-a" {
			t.Fatal("other owner")
		}
		got[f.ID] = f
	}
	for _, id := range []string{"image-current", "file-current", "canvas-current", "image-history", "template-file", "historical-table-file", "member-a", "member-b", "connection-a", "sync-file", "checkpoint-file", "remote-intent", "stage-a", "retained-history", "asset-intent", "batch-a"} {
		if _, ok := got[id]; !ok {
			t.Errorf("missing slot %s", id)
		}
	}
	for _, id := range []string{"ordinary-text", "remote-block-not-asset", "private-token", "private-proof", "private-future-row", "note-b", "book-b"} {
		if _, ok := got[id]; ok {
			t.Errorf("selected non-slot %s", id)
		}
	}
	if !got["retained-history"].Archived || !got["historical-table-file"].Historical {
		t.Fatal("lost historical scope")
	}
	if _, err := json.Marshal(facts[0]); err == nil {
		t.Fatal("private fact serialized")
	}
	if strings.Contains(fmt.Sprint(facts[0]), "owner-a") {
		t.Fatal("private format")
	}
	raw, _ := json.Marshal(s)
	if strings.Contains(string(raw), "owner-a") {
		t.Fatal("summary leak")
	}
	again, _ := collectThought(t, db)
	if again.SHA256 != s.SHA256 {
		t.Fatal("unstable evidence")
	}
	q = freezeFixture(t, q, db)
	attested, err := ReadSourceBusiness(context.Background(), SourceBusinessReader(), q, "owner-a", func(SourceBusinessFact) error { return nil })
	if err != nil || !attested.SourceAttested || !attested.DatabaseReferencesComplete {
		t.Fatal("public reader", err)
	}
	if st, _ := sourceEvidence(t, q.Database.Path), q.Database; st != q.Database {
		t.Fatal("source changed")
	}
}
func TestSourceBusinessRefusesBrokenOwnershipPinsAndJournal(t *testing.T) {
	cases := map[string]string{
		"note-owner":             `UPDATE thought_notes SET owner_user_id='owner-b' WHERE id='note-a'`,
		"cross-book-parent":      `UPDATE thought_notes SET parent_id='note-b' WHERE id='note-a'`,
		"foreign-note-reference": `UPDATE thought_notes SET document='{"type":"doc","content":[{"type":"documentReference","attrs":{"noteId":"note-b"}}]}' WHERE id='note-a'`,
		"journal-key":            `UPDATE thought_data_changes SET changes='[{"key":"unknown:record-a","before":null,"after":null}]' WHERE revision=3`,
		"journal-before":         `UPDATE thought_data_changes SET changes='[{"key":"record:table-a:record-a","before":null,"after":null}]' WHERE revision=3`,
		"checkpoint-drift":       `UPDATE thought_data_changes SET checkpoint='{"tables":[],"records":{}}' WHERE revision=3`,
		"duplicate-json":         `UPDATE thought_notes SET document='{"type":"doc","type":"attachment"}' WHERE id='note-a'`,
		"dropped-table":          `DROP TABLE thought_reading_states`,
	}
	for name, sql := range cases {
		t.Run(name, func(t *testing.T) {
			_, db := sourceFixture(t)
			completeThoughtRows(t, db)
			sourceSQL(t, db, sql)
			if _, err := selectSourceBusiness(context.Background(), db, "owner-a", func(SourceBusinessFact) error { return nil }); err == nil {
				t.Fatal("accepted invalid source")
			}
		})
	}
	for name, sql := range map[string]string{
		"missing-pin":         `DELETE FROM thought_note_assets WHERE asset_id='image-current'`,
		"missing-history-pin": `DELETE FROM thought_data_assets`,
		"missing-anchor":      `UPDATE thought_data_changes SET checkpoint=NULL WHERE revision=1`,
	} {
		t.Run(name, func(t *testing.T) {
			_, db := sourceFixture(t)
			completeThoughtRows(t, db)
			sourceSQL(t, db, sql)
			s, _ := collectThought(t, db)
			if s.DatabaseReferencesComplete || len(s.Unresolved) == 0 {
				t.Fatal("unresolved history declared complete")
			}
		})
	}
}

func TestSourceBusinessLegacyTableMetadataAndJSONNull(t *testing.T) {
	_, db := sourceFixture(t)
	completeThoughtRows(t, db)
	// Real Source JSON columns distinguish neither kind of absent checkpoint.
	// Older table entities predate optional groups/config/options metadata.
	var raw string
	if e := db.QueryRow(`SELECT changes FROM thought_data_changes WHERE revision=3`).Scan(&raw); e != nil {
		t.Fatal(e)
	}
	var changes []map[string]any
	if json.Unmarshal([]byte(raw), &changes) != nil {
		t.Fatal("changes")
	}
	for _, change := range changes {
		for _, side := range []string{"before", "after"} {
			if entity, ok := change[side].(map[string]any); ok {
				if fields, ok := entity["fields"].([]any); ok {
					delete(entity, "groups")
					for _, value := range fields {
						field := value.(map[string]any)
						delete(field, "config")
						delete(field, "options")
					}
				}
			}
		}
	}
	sourceSQL(t, db, `UPDATE thought_data_changes SET changes=?,checkpoint='null' WHERE revision=3`, rawJSON(t, changes))
	s, facts := collectThought(t, db)
	if !s.DatabaseReferencesComplete {
		t.Fatal("legacy history incomplete")
	}
	found := false
	for _, f := range facts {
		if f.ID == "historical-table-file" {
			found = true
		}
	}
	if !found {
		t.Fatal("lost converted attachment")
	}
}
