package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
)

func communityLeaseFixture(t *testing.T) (*Store, string, string, string) {
	t.Helper()
	s, _, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, s)
	file, err := s.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "lease-original", Filename: "original.svg", MIME: "image/svg+xml", Data: []byte(`<svg width="20" height="10"><rect width="20" height="10" fill="red"/></svg>`), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{"type": "doc", "content": []any{map[string]any{"type": "image", "attrs": map[string]any{"assetId": file.ID}}}}
	first, err := s.CreateNote(ctx, "owner", "lease-first", noteBody(t, base.ID, 0, doc), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateNote(ctx, "owner", "lease-second", noteBody(t, base.ID, 1, doc), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	published, err := s.PublishCommunity(ctx, communityAccess("owner", "admin"), base.ID, "lease-publish", parsePublish(t, 0, []map[string]any{articleSetting(first.ID, "public", 0), articleSetting(second.ID, "public", 0)}, nil))
	if err != nil {
		t.Fatal(err)
	}
	return s, published.Publication.ID, file.ID, base.ID
}
func TestCommunityLeaseKeepsOriginalArticleWhenUnspecifiedNoteCouldSelectAnother(t *testing.T) {
	s, pub, asset, _ := communityLeaseFixture(t)
	ctx := context.Background()
	access := communityAccess("reader", "user")
	file, _, lease, err := s.OpenCommunityFileLease(ctx, access, pub, asset, "", false)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if lease.proof.Note == "" {
		t.Fatal("unspecified note did not freeze an article")
	}
	if _, err := json.Marshal(lease); err == nil {
		t.Fatal("serialized private lease")
	}
	if _, err := s.db.Exec(`UPDATE thought_published_articles SET active=0,revision=revision+1 WHERE publication_id=? AND note_id=?`, pub, lease.proof.Note); err != nil {
		t.Fatal(err)
	}
	// A fresh request may legitimately use the second public article. The old
	// derivative scope must not silently switch to that newly chosen evidence.
	another, _, err := s.OpenCommunityFile(ctx, access, pub, asset, "", false)
	if err != nil {
		t.Fatal("second published article unexpectedly unavailable", err)
	}
	another.Close()
	if err := lease.Revalidate(ctx); err == nil {
		t.Fatal("old lease switched to another readable article")
	}
}
func TestCommunityLeaseRejectsPublicationArticleMetadataAndPathChanges(t *testing.T) {
	for _, change := range []string{"publication", "article", "metadata", "path", "identity", "cancel", "closed"} {
		t.Run(change, func(t *testing.T) {
			s, pub, asset, _ := communityLeaseFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			access := communityAccess("reader", "user")
			revoked := false
			access.Refresh = func(context.Context) error {
				if revoked {
					return errors.New("viewer revoked")
				}
				return nil
			}
			file, _, lease, err := s.OpenCommunityFileLease(ctx, access, pub, asset, "", false)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			switch change {
			case "publication":
				_, err = s.db.Exec(`UPDATE thought_publications SET active=0,revision=revision+1 WHERE id=?`, pub)
			case "article":
				_, err = s.db.Exec(`UPDATE thought_published_articles SET revision=revision+1 WHERE publication_id=? AND note_id=?`, pub, lease.proof.Note)
			case "metadata":
				// The public library mutation advances the actual original metadata.
				row, readErr := s.Assets.Describe(ctx, "owner", asset)
				if readErr != nil {
					t.Fatal(readErr)
				}
				revision := row.Revision
				name := "changed"
				_, err = s.Assets.PatchLibraryFile(ctx, "owner", asset, assets.FilePatch{Expected: &revision, DisplayName: &name})
			case "path":
				path := file.Name()
				raw, readErr := os.ReadFile(path)
				if readErr != nil {
					t.Fatal(readErr)
				}
				if err = os.Rename(path, path+".previous"); err == nil {
					err = os.WriteFile(path, raw, 0600)
				}
			case "identity":
				revoked = true
			case "cancel":
				cancel()
			case "closed":
				err = file.Close()
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := lease.Revalidate(ctx); err == nil {
				t.Fatal("changed scope accepted", change)
			}
		})
	}
}
