package storage

import (
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/thought-workshop/internal/document"
)

func TestCommunityFilesRequireCurrentPublishedBodyAndFreshArticleGrant(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	upload := func(id, color string) assets.File {
		t.Helper()
		row, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: id, Filename: id + ".svg", MIME: "image/svg+xml", Data: []byte(`<svg width="10" height="10"><rect width="10" height="10" fill="` + color + `"/></svg>`), MaxBytes: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	cover, publicFile, secretFile, unpublished := upload("cover", "red"), upload("public", "blue"), upload("secret", "green"), upload("private", "purple")
	raw, _ := json.Marshal(map[string]any{"title": base.Title, "cover_asset_id": cover.ID, "expected_revision": 0})
	coverBody, err := document.ParseKnowledge(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PutKnowledge(ctx, "owner", base.ID, "set-cover", coverBody, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	imageDoc := func(id string) map[string]any {
		return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "image", "attrs": map[string]any{"assetId": id}}}}
	}
	publicNote, err := store.CreateNote(ctx, "owner", "public-note", noteBody(t, base.ID, 1, imageDoc(publicFile.ID)), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	secretNote, err := store.CreateNote(ctx, "owner", "secret-note", noteBody(t, base.ID, 2, imageDoc(secretFile.ID)), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	owner, reader, member := communityAccess("owner", "admin"), communityAccess("reader", "user"), communityAccess("member", "user")
	body := parsePublish(t, 0, []map[string]any{articleSetting(publicNote.ID, "public", 0), articleSetting(secretNote.ID, "members", 0, map[string]any{"username": "member", "role": "edit"})}, nil)
	config, err := store.PublishCommunity(ctx, owner, base.ID, "publish-files", body)
	if err != nil {
		t.Fatal(err)
	}
	pub := config.Publication.ID
	file, metadata, err := store.OpenCommunityFile(ctx, reader, pub, publicFile.ID, publicNote.ID, false)
	if err != nil || metadata.ID != publicFile.ID {
		t.Fatal(metadata, err)
	}
	content, err := io.ReadAll(file)
	file.Close()
	if err != nil || len(content) == 0 {
		t.Fatal(err)
	}
	if file, _, err := store.OpenCommunityFile(ctx, reader, pub, secretFile.ID, secretNote.ID, false); err == nil {
		file.Close()
		t.Fatal("private article file became visible")
	}
	if file, _, err := store.OpenCommunityFile(ctx, reader, pub, unpublished.ID, "", false); err == nil {
		file.Close()
		t.Fatal("unpublished source-owner file became visible")
	}
	file, metadata, err = store.OpenCommunityFile(ctx, member, pub, secretFile.ID, secretNote.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	if _, err := db.Exec("INSERT INTO thought_community_uploads(note_id,asset_id,user_id) VALUES(?,?,?)", secretNote.ID, unpublished.ID, "member"); err != nil {
		t.Fatal(err)
	}
	file, _, err = store.OpenCommunityFile(ctx, member, pub, unpublished.ID, secretNote.ID, false)
	if err != nil {
		t.Fatal("editor could not preview its own staged upload", err)
	}
	file.Close()
	if file, _, err := store.OpenCommunityFile(ctx, reader, pub, unpublished.ID, secretNote.ID, false); err == nil {
		file.Close()
		t.Fatal("another viewer used an editor's upload preview")
	}
	raw, _ = json.Marshal(map[string]any{"title": base.Title, "cover_asset_id": nil, "expected_revision": 3})
	coverBody, err = document.ParseKnowledge(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PutKnowledge(ctx, "owner", base.ID, "remove-private-cover", coverBody, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	file, metadata, err = store.OpenCommunityFile(ctx, reader, pub, "", "", true)
	if err != nil || metadata.ID != cover.ID {
		t.Fatal("publication lost retained cover", metadata, err)
	}
	file.Close()
	if err := store.Assets.DeleteLibraryFile(ctx, "owner", cover.ID, 0); err == nil {
		t.Fatal("publication retained cover became deletable")
	}
	raw, _ = json.Marshal(map[string]any{"knowledge_base_id": base.ID, "expected_revision": 0, "document": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph"}}}})
	remove, err := document.ParseNote("ThoughtNotePut", raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PutNote(ctx, "owner", publicNote.ID, "remove-public-image", remove, Author{}, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	if file, _, err := store.OpenCommunityFile(ctx, reader, pub, publicFile.ID, publicNote.ID, false); err == nil {
		file.Close()
		t.Fatal("historical original remained publicly accessible")
	}
	if err := store.Assets.DeleteLibraryFile(ctx, "owner", publicFile.ID, 0); err == nil {
		t.Fatal("private history original was not retained")
	}
	// Revoke after the first source snapshot, before any descriptor is returned.
	racing := member
	calls := 0
	racing.Refresh = func(context.Context) error {
		calls++
		if calls == 2 {
			_, err := db.Exec("UPDATE thought_published_articles SET active=0,revision=revision+1 WHERE publication_id=? AND note_id=?", pub, secretNote.ID)
			return err
		}
		return nil
	}
	if file, _, err := store.OpenCommunityFile(ctx, racing, pub, secretFile.ID, secretNote.ID, false); err == nil {
		file.Close()
		t.Fatal("a revoked article proof opened a descriptor")
	}
}
