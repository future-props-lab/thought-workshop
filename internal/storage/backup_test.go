package storage

import (
	"archive/zip"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

func readBackup(t *testing.T, backup *Backup) (backupPayload, map[string][]byte) {
	t.Helper()
	info, err := backup.File.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatal("backup permissions", info.Mode())
	}
	archive, err := zip.NewReader(backup.File, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, member := range archive.File {
		file, err := member.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(file)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[member.Name] = raw
	}
	var payload backupPayload
	if err := json.Unmarshal(files["manifest.json"], &payload); err != nil {
		t.Fatal(err)
	}
	if _, err := parseBackupManifest(files["manifest.json"]); err != nil {
		t.Fatal("new export cannot be restored", err)
	}
	return payload, files
}

func TestBackupContainsTrashHistoriesTemplatesCheckpointsAndRemovedTableFiles(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	note, table := tableFixture(t, store)
	upload := func(name string) assets.File {
		row, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: name, Filename: name + ".txt", MIME: "text/plain", Data: []byte("Synthetic " + name), MaxBytes: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	current := upload("current")
	historical := upload("historical")
	templateFile := upload("template-only")
	unused := upload("unused")
	table.Fields = append(table.Fields, multitable.Field{ID: "historical-file", Name: "Removed original", Type: "attachment", Position: 4, Options: []multitable.Option{}})
	record := multitable.Record{ID: "row", Values: map[string]any{table.Fields[0].ID: "Preserved", "historical-file": []string{historical.ID}}}
	if _, err := store.ApplyTables(ctx, "owner", note.ID, "add-historical-file", tableBatch(t, 0, multitable.Operation{Op: "table.put", Table: &table}, multitable.Operation{Op: "records.put", TableID: table.ID, Records: []multitable.Record{record}}), Author{ID: "author"}, nil); err != nil {
		t.Fatal(err)
	}
	table.Fields = table.Fields[:4]
	if _, err := store.ApplyTables(ctx, "owner", note.ID, "remove-historical-field", tableBatch(t, 1, multitable.Operation{Op: "table.put", Table: &table}), Author{ID: "author"}, nil); err != nil {
		t.Fatal(err)
	}
	base, err := store.GetKnowledge(ctx, "owner", note.KnowledgeID)
	if err != nil {
		t.Fatal(err)
	}
	body := noteBody(t, base.ID, base.Revision, map[string]any{"type": "doc", "content": []any{map[string]any{"type": "attachment", "attrs": map[string]any{"assetId": current.ID}}}})
	plain, err := store.CreateNote(ctx, "owner", "plain", body, Author{ID: "editor", Name: "Original name"}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	history, err := store.History(ctx, "owner", plain.ID, nil, 30)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, err := store.CreateCheckpoint(ctx, "owner", plain.ID, "checkpoint", knowledgetools.CheckpointInput{Name: "Saved", History: history.Items[0].ID, Expected: 0})
	if err != nil {
		t.Fatal(err)
	}
	templateRaw, _ := json.Marshal(map[string]any{"name": "Portable template", "document": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "attachment", "attrs": map[string]any{"assetId": templateFile.ID}}}}})
	templateBody, err := knowledgetools.DecodeTemplate(templateRaw, false)
	if err != nil {
		t.Fatal(err)
	}
	template, err := store.SaveTemplate(ctx, "owner", "", "portable-template", templateBody)
	if err != nil {
		t.Fatal(err)
	}
	// The real transition closes normal reads. Backup must include its original
	// home, documents, journals and snapshots without reopening the library.
	base, err = store.GetKnowledge(ctx, "owner", base.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.TransitionKnowledge(ctx, "owner", base.ID, "trash-library", base.Revision, false, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetNote(ctx, "owner", note.ID); err == nil {
		t.Fatal("trash became readable")
	}
	staging := t.TempDir()
	backup, err := store.ExportBackup(ctx, "owner", "", staging)
	if err != nil {
		t.Fatal(err)
	}
	payload, files := readBackup(t, backup)
	if payload.Format != "thought-workshop-backup" || payload.Version != 9 || len(payload.Knowledge) != 1 || payload.Knowledge[0].Deleted == nil || len(payload.Notes) != 3 || len(payload.History) != 3 || len(payload.Templates) != 1 || payload.Templates[0].ID != template.ID || len(payload.Checkpoints) != 1 || payload.Checkpoints[0].ID != checkpoint.ID {
		t.Fatal("business closure incomplete")
	}
	data := payload.Multitables[note.ID]
	if data.Revision != 2 || len(data.History) != 3 || len(data.State.AssetIDs()) != 0 || data.History[1].Author == nil || *data.History[1].Author != "author" {
		t.Fatal("table history lost")
	}
	if len(payload.Assets) != 3 || len(files) != 4 || files["assets/"+unused.ID] != nil {
		t.Fatal("attachment closure includes private unused file")
	}
	for _, asset := range []assets.File{current, historical, templateFile} {
		if string(files["assets/"+asset.ID]) != "Synthetic "+strings.TrimSuffix(asset.OriginalFilename, ".txt") {
			t.Fatal("original bytes changed")
		}
	}
	root := backup.root
	if err := backup.Close(); err != nil {
		t.Fatal(err)
	}
	if err := backup.Close(); err != nil {
		t.Fatal("close not idempotent", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("response files retained")
	}
	selected, err := store.ExportBackup(ctx, "owner", base.ID, staging)
	if err != nil {
		t.Fatal(err)
	}
	defer selected.Close()
	selectedPayload, selectedFiles := readBackup(t, selected)
	if len(selectedPayload.Templates) != 0 || len(selectedPayload.Assets) != 2 || selectedFiles["assets/"+templateFile.ID] != nil {
		t.Fatal("selected backup included global templates")
	}
	if _, err := store.ExportBackup(ctx, "foreign", base.ID, staging); err == nil {
		t.Fatal("cross-account selected export")
	}
	foreign, err := store.ExportBackup(ctx, "foreign", "", staging)
	if err != nil {
		t.Fatal(err)
	}
	defer foreign.Close()
	foreignPayload, foreignFiles := readBackup(t, foreign)
	if len(foreignPayload.Notes) != 0 || len(foreignPayload.Templates) != 0 || len(foreignFiles) != 1 {
		t.Fatal("cross-account full export")
	}
	if rows(t, db, "SELECT count(*) FROM thought_note_history") != 3 {
		t.Fatal("backup mutated histories")
	}
}

func TestBackupRejectsMissingOriginalCorruptHistoryAndCancelledRequestsWithoutArtifacts(t *testing.T) {
	store, db, files := fixture(t)
	ctx := context.Background()
	note, table := tableFixture(t, store)
	staging := t.TempDir()
	if _, err := db.Exec("UPDATE thought_data_changes SET checkpoint=NULL,changes='[]' WHERE note_id=?", note.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ExportBackup(ctx, "owner", "", staging); err == nil {
		t.Fatal("incomplete table chain exported")
	}
	state := multitable.Snapshot{Tables: []multitable.Table{table}, Records: map[string][]multitable.Record{table.ID: {}}}
	raw, _ := json.Marshal(state)
	if _, err := db.Exec("UPDATE thought_data_changes SET checkpoint=? WHERE note_id=?", string(raw), note.ID); err != nil {
		t.Fatal(err)
	}
	asset, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "missing", Filename: "missing.txt", MIME: "text/plain", Data: []byte("Original"), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	base, err := store.GetKnowledge(ctx, "owner", note.KnowledgeID)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := store.CreateNote(ctx, "owner", "missing-original-note", noteBody(t, base.ID, base.Revision, map[string]any{"type": "doc", "content": []any{map[string]any{"type": "attachment", "attrs": map[string]any{"assetId": asset.ID}}}}), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Exec("UPDATE visual_assets SET byte_size=byte_size+1 WHERE id=?", asset.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ExportBackup(ctx, "owner", "", staging); err == nil {
		t.Fatal("missing original silently omitted")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.ExportBackup(cancelled, "owner", "", staging); err == nil {
		t.Fatal("cancelled backup succeeded")
	}
	entries, err := os.ReadDir(staging)
	if err != nil || len(entries) != 0 {
		t.Fatal("failed backup left partial files", err)
	}
	// Historical forward fields survive a normal read; the editor validator
	// still refuses to commit an unknown node from that read.
	legacy := `{"type":"doc","extension":{"id":9007199254740993},"content":[{"type":"futureWidget","text":"Original"}]}`
	if _, err := db.Exec("UPDATE thought_notes SET document=? WHERE id=?", legacy, plain.ID); err != nil {
		t.Fatal(err)
	}
	read, err := store.GetNote(ctx, "owner", plain.ID)
	if err != nil || !strings.Contains(string(read.Document), "9007199254740993") {
		t.Fatal("historical read lost fields", err)
	}
	if _, err := document.Normalize(read.Document); err == nil {
		t.Fatal("unknown historical node became writable")
	}
}
