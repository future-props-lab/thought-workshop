package storage

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func TestPurgeErasesCachedContentAndPreventsCreateEditAndDeleteReplays(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	secret := "Synthetic private content to erase"
	body := noteBody(t, base.ID, 0, map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": secret}}}}})
	note, err := store.CreateNote(ctx, "owner", "erased-create", body, Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	moved, err := store.Move(ctx, "owner", base.ID, "erased-move", note.ID, 1, nil, nil, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	current, err := store.GetNote(ctx, "owner", note.ID)
	if err != nil {
		t.Fatal(err)
	}
	trashed, err := store.TransitionNote(ctx, "owner", note.ID, "erased-trash", current.Revision, moved.Knowledge.Revision, "trash", false, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	currentBase, err := store.GetKnowledge(ctx, "owner", base.ID)
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := store.TransitionNote(ctx, "owner", note.ID, "erased-purge", trashed.Revision, currentBase.Revision, "purge", false, context.Context.Err)
	if err != nil || !strings.Contains(string(deleted.Document), secret) {
		t.Fatal("initial deletion snapshot contract changed", err)
	}
	var retained int
	if err := db.QueryRow("SELECT count(*) FROM project_operation_receipts WHERE instr(result,?)>0", secret).Scan(&retained); err != nil || retained != 0 {
		t.Fatal("permanent purge retained cached body", retained, err)
	}
	for _, retry := range []func() error{
		func() error {
			_, err := store.CreateNote(ctx, "owner", "erased-create", body, Author{}, context.Context.Err)
			return err
		},
		func() error {
			_, err := store.Move(ctx, "owner", base.ID, "erased-move", note.ID, 1, nil, nil, context.Context.Err)
			return err
		},
		func() error {
			_, err := store.TransitionNote(ctx, "owner", note.ID, "erased-purge", trashed.Revision, currentBase.Revision, "purge", false, context.Context.Err)
			return err
		},
	} {
		err := retry()
		var public *fault.Error
		if !errors.As(err, &public) || public.Status != 410 {
			t.Fatal("deleted content replayable or recreated", err)
		}
	}
	if rows(t, db, "SELECT count(*) FROM thought_notes WHERE is_home=0") != 0 || rows(t, db, "SELECT count(*) FROM thought_note_history WHERE note_id='"+note.ID+"'") != 0 {
		t.Fatal("purged business was resurrected")
	}
}
