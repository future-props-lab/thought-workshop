package storage

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/community"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

type preparedCommunityRevocation struct {
	*assets.Store
	revoke func() error
}

func (w *preparedCommunityRevocation) PrepareLibraryReferences(ctx context.Context, owner, service string, change assets.ReferenceChange) (assets.ReferenceReceipt, error) {
	receipt, err := w.Store.PrepareLibraryReferences(ctx, owner, service, change)
	if err == nil && w.revoke != nil {
		run := w.revoke
		w.revoke = nil
		err = run()
	}
	return receipt, err
}
func communityNoteBody(t *testing.T, revision int64, doc any) community.NotePut {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"expected_revision": revision, "title": "Community edited", "document": doc})
	body, err := community.DecodeNotePut(raw)
	if err != nil {
		t.Fatal(err)
	}
	return body
}
func TestCommunityEditGuardsHiddenFilesReferencesCASAndCachedResults(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	parent, err := store.CreateNote(ctx, "owner", "hidden-parent", noteBody(t, base.ID, 0, nil), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	body := noteBody(t, base.ID, 1, nil)
	body.ParentID = &parent.ID
	note, err := store.CreateNote(ctx, "owner", "editable", body, Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	owner, member := communityAccess("owner", "admin"), communityAccess("member", "user")
	config, err := store.PublishCommunity(ctx, owner, base.ID, "publish-edit", parsePublish(t, 0, []map[string]any{articleSetting(note.ID, "public", 0, map[string]any{"username": "member", "role": "edit"})}, nil))
	if err != nil {
		t.Fatal(err)
	}
	pub := config.Publication.ID
	doc := map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Collaborative text"}}}}}
	edit := communityNoteBody(t, 0, doc)
	saved, err := store.SaveCommunityNote(ctx, member, pub, note.ID, "save-once", edit, Author{ID: "member", Name: "Member"})
	if err != nil || saved.Note.Revision != 1 || saved.Note.ParentID != nil || saved.Role != community.Edit {
		t.Fatal(saved, err)
	}
	replayed, err := store.SaveCommunityNote(ctx, member, pub, note.ID, "save-once", edit, Author{})
	if err != nil || !multitable.Equal(replayed, saved) {
		t.Fatal("community edit receipt replay", replayed, err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_note_history") != 4 {
		t.Fatal("community edit history duplicated")
	}
	if _, err := store.SaveCommunityNote(ctx, member, pub, note.ID, "stale", edit, Author{}); err == nil {
		t.Fatal("stale community save accepted")
	} else {
		var public *fault.Error
		if !errors.As(err, &public) || public.Status != 409 || strings.Contains(string(public.Current), parent.ID) {
			t.Fatal("stale current response exposed hidden ancestry", err)
		}
	}
	hidden, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "hidden-image", Filename: "private.svg", MIME: "image/svg+xml", Data: []byte(`<svg width="10" height="10"><path d="M0 0h1"/></svg>`), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	image := map[string]any{"type": "doc", "content": []any{map[string]any{"type": "image", "attrs": map[string]any{"assetId": hidden.ID}}}}
	if _, err := store.SaveCommunityNote(ctx, member, pub, note.ID, "guess-file", communityNoteBody(t, 1, image), Author{}); err == nil {
		t.Fatal("editor introduced a guessed private source file")
	}
	reference := map[string]any{"type": "doc", "content": []any{map[string]any{"type": "documentCard", "attrs": map[string]any{"noteId": parent.ID}}}}
	if _, err := store.SaveCommunityNote(ctx, member, pub, note.ID, "guess-reference", communityNoteBody(t, 1, reference), Author{}); err == nil {
		t.Fatal("editor introduced an unpublished private source reference")
	}
	if _, err := store.CommunityPermissions(ctx, owner, pub, "revoke-edit", parsePermissions(t, []map[string]any{articleSetting(note.ID, "public", 1)})); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveCommunityNote(ctx, member, pub, note.ID, "save-once", edit, Author{}); err == nil {
		t.Fatal("cached write result bypassed current editor revocation")
	}
}
func TestCommunityEditRechecksArticleAfterAssetPreparation(t *testing.T) {
	store, db, files := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	note, err := store.CreateNote(ctx, "owner", "editable", noteBody(t, base.ID, 0, nil), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	owner, member := communityAccess("owner", "admin"), communityAccess("member", "user")
	config, err := store.PublishCommunity(ctx, owner, base.ID, "publish-edit", parsePublish(t, 0, []map[string]any{articleSetting(note.ID, "members", 0, map[string]any{"username": "member", "role": "edit"})}, nil))
	if err != nil {
		t.Fatal(err)
	}
	pub := config.Publication.ID
	wrapper := &preparedCommunityRevocation{Store: store.Assets, revoke: func() error {
		_, err := db.Exec("UPDATE thought_published_articles SET active=0,revision=revision+1 WHERE publication_id=? AND note_id=?", pub, note.ID)
		return err
	}}
	store.References, err = retention.New(db, wrapper, "thought_reference_mutations", "thought")
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Must not commit"}}}}}
	if _, err := store.SaveCommunityNote(ctx, member, pub, note.ID, "racing-save", communityNoteBody(t, 0, doc), Author{}); err == nil {
		t.Fatal("edit committed after article revocation")
	}
	current, err := store.GetNote(ctx, "owner", note.ID)
	if err != nil || current.Revision != 0 || rows(t, db, "SELECT count(*) FROM thought_note_history") != 2 || rows(t, files, "SELECT count(*) FROM asset_prepared_pins") != 0 {
		t.Fatal("revoked edit changed business state or leaked pins", current, err)
	}
}
