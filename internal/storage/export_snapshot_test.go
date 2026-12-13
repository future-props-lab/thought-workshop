package storage

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/thought-workshop/internal/document"
)

func TestLibraryExportSnapshotCollectsDocumentsAndAssets(t *testing.T) {
	store, _, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	image, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "export-image", Filename: "cover.svg", MIME: "image/svg+xml", Data: []byte(`<svg width="10" height="10"><rect width="10" height="10" fill="red"/></svg>`), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"title": base.Title, "cover_asset_id": image.ID, "expected_revision": base.Revision})
	coverBody, err := document.ParseKnowledge(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PutKnowledge(ctx, "owner", base.ID, "export-cover", coverBody, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{"type": "doc", "content": []any{map[string]any{"type": "image", "attrs": map[string]any{"assetId": image.ID}}}}
	note, err := store.CreateNote(ctx, "owner", "export-note", noteBody(t, base.ID, base.Revision+1, doc), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := store.LibraryExportSnapshot(ctx, "owner", base.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.KnowledgeBase.ID != base.ID || snapshot.KnowledgeBase.CoverID == nil || *snapshot.KnowledgeBase.CoverID != image.ID {
		t.Fatal("snapshot knowledge base", snapshot.KnowledgeBase)
	}
	if len(snapshot.Documents) != 2 || len(snapshot.AssetIDs) != 1 || snapshot.AssetIDs[0] != image.ID {
		t.Fatal("snapshot documents and assets", len(snapshot.Documents), snapshot.AssetIDs)
	}
	found := false
	for _, raw := range snapshot.Documents {
		var value map[string]any
		if err := json.Unmarshal(raw, &value); err != nil {
			t.Fatal(err)
		}
		if value["kind"] != "note" {
			t.Fatalf("document kind %v", value["kind"])
		}
		if value["id"] == note.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("created note missing from snapshot")
	}
	if _, err := store.LibraryExportSnapshot(ctx, "other", base.ID); err == nil {
		t.Fatal("snapshot crossed owner boundary")
	}
}
