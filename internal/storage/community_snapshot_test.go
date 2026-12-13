package storage

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
)

func TestCommunitySnapshotFollowsReaderVisibility(t *testing.T) {
	store, _, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	file, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "community-snapshot-image", Filename: "article.svg", MIME: "image/svg+xml", Data: []byte(`<svg width="10" height="10"><rect width="10" height="10" fill="blue"/></svg>`), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{"type": "doc", "content": []any{map[string]any{"type": "image", "attrs": map[string]any{"assetId": file.ID}}}}
	article, err := store.CreateNote(ctx, "owner", "snapshot-article", noteBody(t, base.ID, base.Revision, doc), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := store.CreateNote(ctx, "owner", "snapshot-hidden", noteBody(t, base.ID, base.Revision+1, nil), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	owner, reader, member := communityAccess("owner", "admin"), communityAccess("reader", "user"), communityAccess("member", "user")
	body := parsePublish(t, 0, []map[string]any{articleSetting(article.ID, "public", 0), articleSetting(hidden.ID, "members", 0, map[string]any{"username": "member", "role": "read"})}, nil)
	config, err := store.PublishCommunity(ctx, owner, base.ID, "publish-snapshot", body)
	if err != nil {
		t.Fatal(err)
	}
	pub := config.Publication.ID
	visible, err := store.CommunitySnapshot(ctx, reader, pub)
	if err != nil {
		t.Fatal(err)
	}
	if visible.KnowledgeBase.ID != pub || len(visible.Documents) != 1 || len(visible.AssetIDs) != 1 || visible.AssetIDs[0] != file.ID {
		t.Fatal("reader snapshot", visible)
	}
	var document map[string]any
	if err := json.Unmarshal(visible.Documents[0], &document); err != nil {
		t.Fatal(err)
	}
	if document["id"] != article.ID || document["kind"] != "note" {
		t.Fatal("reader snapshot document", document)
	}
	managed, err := store.CommunitySnapshot(ctx, member, pub)
	if err != nil || len(managed.Documents) != 2 {
		t.Fatal("member snapshot", managed, err)
	}
	if _, err := store.CommunitySnapshot(ctx, communityAccess("other-admin", "admin"), "missing"); err == nil {
		t.Fatal("unknown publication returned a snapshot")
	}
}
