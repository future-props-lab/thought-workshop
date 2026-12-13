package storage

import (
	"context"
	"testing"
)

func TestCommunityUploadRequiresArticleEditAndRecordsGrant(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	article, err := store.CreateNote(ctx, "owner", "upload-article", noteBody(t, base.ID, base.Revision, nil), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	owner, reader, member := communityAccess("owner", "admin"), communityAccess("reader", "user"), communityAccess("member", "user")
	body := parsePublish(t, 0, []map[string]any{articleSetting(article.ID, "public", 0, map[string]any{"username": "member", "role": "edit"})}, nil)
	config, err := store.PublishCommunity(ctx, owner, base.ID, "publish-upload", body)
	if err != nil {
		t.Fatal(err)
	}
	pub := config.Publication.ID
	if _, err := store.UploadCommunityAttachment(ctx, reader, pub, article.ID, "reader-upload", "note.txt", "text/plain", []byte("reader"), 1<<20); err == nil {
		t.Fatal("reader uploaded without article edit")
	}
	file, err := store.UploadCommunityAttachment(ctx, member, pub, article.ID, "member-upload", "note.txt", "text/plain", []byte("editor"), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if file.OriginalFilename != "note.txt" || file.MIMEType != "text/plain" {
		t.Fatal("uploaded file", file)
	}
	if rows(t, db, "SELECT count(*) FROM thought_community_uploads WHERE note_id='"+article.ID+"' AND asset_id='"+file.ID+"' AND user_id='member'") != 1 {
		t.Fatal("community upload grant not recorded")
	}
	replayed, err := store.UploadCommunityAttachment(ctx, member, pub, article.ID, "member-upload", "note.txt", "text/plain", []byte("editor"), 1<<20)
	if err != nil || replayed.ID != file.ID {
		t.Fatal("community upload replay", replayed, err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_community_uploads WHERE note_id='"+article.ID+"'") != 1 {
		t.Fatal("replay duplicated the grant")
	}
}
