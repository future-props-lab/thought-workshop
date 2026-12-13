package storage

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestImportCannotPublishIncompleteBusinessRows(t *testing.T) {
	content := portableImportFixture(t)
	for _, event := range []string{
		"INSERT ON thought_knowledge_bases",
		"INSERT ON thought_notes",
		"INSERT ON thought_note_assets",
		"INSERT ON thought_data_fields",
		"INSERT ON thought_data_views",
		"INSERT ON thought_data_records",
		"INSERT ON thought_data_assets",
		"INSERT ON thought_note_history",
		"INSERT ON thought_history_assets",
		"INSERT ON thought_templates",
		"INSERT ON thought_template_assets",
		"INSERT ON thought_checkpoints",
		"UPDATE OF created_at ON thought_data_changes",
		"UPDATE OF revision ON thought_notes",
	} {
		t.Run(event, func(t *testing.T) {
			store, db, files := fixture(t)
			// Allow preflight, then ignore one kind of write during actual publication.
			when := "EXISTS (SELECT 1 FROM thought_archive_imports WHERE state='commit')"
			if event == "INSERT ON thought_note_history" {
				when += " AND NEW.source!='import' AND EXISTS (SELECT 1 FROM thought_notes WHERE id=NEW.note_id AND is_home=1)"
			}
			if _, err := db.Exec("CREATE TRIGGER ignore_business BEFORE " + event + " WHEN " + when + " BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
			_, err := store.ImportBackup(t.Context(), "destination", "staged", bytes.NewReader(content), ImportOptions{Staging: t.TempDir()})
			var public *fault.Error
			if !errors.As(err, &public) || public.Status != 503 ||
				rows(t, db, "SELECT count(*) FROM thought_archive_imports WHERE state='commit'") != 1 ||
				rows(t, db, "SELECT count(*) FROM thought_knowledge_bases") != 0 {
				t.Fatal("incomplete publication was not rolled back", err)
			}
			if _, err := db.Exec("DROP TRIGGER ignore_business"); err != nil {
				t.Fatal(err)
			}
			if err := store.RecoverImportsExclusive(t.Context()); err != nil {
				t.Fatal(err)
			}
			if rows(t, db, "SELECT count(*) FROM thought_archive_imports WHERE state='published'") != 1 ||
				rows(t, db, "SELECT count(*) FROM thought_note_history") != 6 ||
				rows(t, db, "SELECT count(*) FROM thought_note_assets") != 1 ||
				rows(t, db, "SELECT count(*) FROM thought_data_fields") != 4 ||
				rows(t, db, "SELECT count(*) FROM thought_data_views") != 1 ||
				rows(t, db, "SELECT count(*) FROM thought_data_records") != 1 ||
				rows(t, db, "SELECT count(*) FROM thought_data_assets") != 1 ||
				rows(t, db, "SELECT count(*) FROM thought_history_assets") != 2 ||
				rows(t, db, "SELECT count(*) FROM thought_template_assets") != 1 ||
				rows(t, db, "SELECT count(*) FROM thought_checkpoints") != 1 ||
				rows(t, files, "SELECT count(*) FROM visual_assets") != 1 {
				t.Fatal("retry did not restore the original batch")
			}
		})
	}
}

func TestIgnoredHistoryAssetRollsBackNoteCreation(t *testing.T) {
	store, db, _ := fixture(t)
	base := knowledge(t, store)
	asset, err := store.Assets.UploadLibrary(t.Context(), "owner", assets.Upload{RequestID: "original", Filename: "original.txt", MIME: "text/plain", Data: []byte("Synthetic original"), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	body := noteBody(t, base.ID, base.Revision, map[string]any{"type": "doc", "content": []any{map[string]any{"type": "attachment", "attrs": map[string]any{"assetId": asset.ID}}}})
	if _, err := db.Exec("CREATE TRIGGER ignore_asset BEFORE INSERT ON thought_history_assets BEGIN SELECT RAISE(IGNORE); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateNote(t.Context(), "owner", "history-asset", body, Author{}, context.Context.Err); err == nil || rows(t, db, "SELECT count(*) FROM thought_notes WHERE is_home=0") != 0 {
		t.Fatal("note committed without a history asset", err)
	}
	if _, err := db.Exec("DROP TRIGGER ignore_asset"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateNote(t.Context(), "owner", "history-asset", body, Author{}, context.Context.Err); err != nil || rows(t, db, "SELECT count(*) FROM thought_history_assets") != 1 {
		t.Fatal("note retry did not restore the attachment", err)
	}
}
