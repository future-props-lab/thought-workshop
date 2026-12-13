package storage

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
)

func TestArchiveCommitSurvivesColdRecovery(t *testing.T) {
	ctx := t.Context()
	content := portableImportFixture(t)
	root := newStorageRoot(t)
	store, db, files := openStorageFixture(t, root)
	untouched := knowledge(t, store)
	restart := func() {
		t.Helper()
		if err := errors.Join(files.Close(), db.Close()); err != nil {
			t.Fatal(err)
		}
		store, db, files = openStorageFixture(t, root)
		if err := store.References.RecoverBeforeServing(ctx); err != nil {
			t.Fatal(err)
		}
		t.Logf("fresh connection temp_store=%d", rows(t, db, "PRAGMA temp_store"))
	}
	if _, err := db.Exec(`CREATE TRIGGER interrupt_publish BEFORE INSERT ON thought_knowledge_bases
 WHEN EXISTS (SELECT 1 FROM thought_archive_imports WHERE state='commit') BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	opts := ImportOptions{Staging: t.TempDir()}
	retry := func() (ImportResult, error) {
		return store.ImportBackup(ctx, "destination", "pending-archive", bytes.NewReader(content), opts)
	}
	pending := func(err error) {
		t.Helper()
		var public *fault.Error
		if !errors.As(err, &public) || public.Status != 503 ||
			rows(t, db, "SELECT count(*) FROM thought_archive_imports WHERE state='commit'") != 1 ||
			rows(t, db, "SELECT count(*) FROM thought_knowledge_bases") != 1 {
			t.Fatal("incomplete import lost its plan or published partial content", err)
		}
	}
	_, err := retry()
	pending(err)
	restart()
	pending(store.RecoverImportsExclusive(ctx))
	if _, err = db.Exec("DROP TRIGGER interrupt_publish"); err != nil {
		t.Fatal(err)
	}
	restart()
	if err = store.RecoverImportsExclusive(ctx); err != nil {
		t.Fatal("cold recovery with valid plan", err)
	}
	if err = store.RecoverImportsExclusive(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetKnowledge(ctx, "owner", untouched.ID); err != nil || !reflect.DeepEqual(got, untouched) {
		t.Fatal("unrelated knowledge changed", err)
	}
	saved, err := retry()
	if err != nil || len(saved.Knowledge) != 1 || len(saved.Notes) != 2 {
		t.Fatal("first replay", err)
	}
	replayed, err := retry()
	if err != nil || !reflect.DeepEqual(saved, replayed) {
		t.Fatal("second replay", err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_archive_imports WHERE state='published'") != 1 ||
		rows(t, db, "SELECT count(*) FROM thought_knowledge_bases") != 2 ||
		rows(t, files, "SELECT count(*) FROM visual_assets") != 1 {
		t.Fatal("unexpected import count")
	}
	body, err := document.ParseKnowledge([]byte(`{"title":"After recovery","expected_revision":0}`), true)
	if err != nil {
		t.Fatal(err)
	}
	write := func() (KnowledgeBase, error) {
		return store.PutKnowledge(ctx, "owner", untouched.ID, "after-import", body, context.Context.Err)
	}
	changed, err := write()
	if err != nil || changed.Revision != 1 || changed.Title != "After recovery" {
		t.Fatal("write after recovery", err)
	}
	// Exercise explicit owner cleanup independently of the workshop’s editor policy.
	if err := operations.ClearSessionOwner(ctx, db, "destination"); err != nil {
		t.Fatal(err)
	}
	var public *fault.Error
	if _, err = retry(); !errors.As(err, &public) || public.Status != 410 {
		t.Fatal("cleared receipt was replayed", err)
	}
	if got, err := write(); err != nil || !reflect.DeepEqual(got, changed) {
		t.Fatal("clearing one owner expired another receipt", err)
	}
	if err := operations.ClearSessionOwner(ctx, db, "owner"); err != nil {
		t.Fatal(err)
	}
	if rows(t, db, "SELECT count(*) FROM sqlite_temp_master WHERE name='fpl_session_operation_results'") != 0 {
		t.Fatal("retained temporary operation bodies")
	}
	restart()
	if err = store.RecoverImportsExclusive(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = retry(); !errors.As(err, &public) || public.Status != 410 {
		t.Fatal("restart replayed expired request", err)
	}
	// The fixture deliberately exports a trashed library. Recovery must not restore it.
	if imported, err := loadKnowledge(ctx, db, "destination", saved.Knowledge[0], true); err != nil || imported.Deleted == nil ||
		rows(t, db, "SELECT count(*) FROM thought_knowledge_bases") != 2 {
		t.Fatal("cleanup changed imported knowledge", err)
	}
	if got, err := store.GetKnowledge(ctx, "owner", untouched.ID); err != nil || got.Title != changed.Title || got.Revision != changed.Revision {
		t.Fatal("unrelated edit lost", err)
	}
}
