package storage

import (
	"context"
	"testing"
)

func TestDirectoryMoveAndTrashKeepOwnershipCASAndPublicationBoundaries(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	parent, err := store.CreateDocument(ctx, "owner", "parent", noteBody(t, base.ID, 0, nil), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	childBody := noteBody(t, base.ID, 1, nil)
	childBody.ParentID = &parent.ID
	child, err := store.CreateDocument(ctx, "owner", "child", childBody, Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	another, err := store.CreateDocument(ctx, "owner", "another", noteBody(t, base.ID, 2, nil), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Move(ctx, "owner", base.ID, "cycle", parent.ID, 3, &child.ID, nil, context.Context.Err); err == nil {
		t.Fatal("directory cycle accepted")
	}
	current, err := store.GetKnowledge(ctx, "owner", base.ID)
	if err != nil || current.Revision != 3 {
		t.Fatal("failed move consumed directory revision", err)
	}
	moved, err := store.Move(ctx, "owner", base.ID, "move-once", another.ID, 3, nil, &parent.ID, context.Context.Err)
	if err != nil || moved.Knowledge.Revision != 4 {
		t.Fatal(moved, err)
	}
	if replay, err := store.Move(ctx, "owner", base.ID, "move-once", another.ID, 3, nil, &parent.ID, context.Context.Err); err != nil || replay.Knowledge.Revision != 4 {
		t.Fatal("move replay consumed another revision", err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO thought_publications(id,owner_user_id,knowledge_base_id,publisher_id,title,description,active,is_official,read_only,editable_platform_roles,revision,updated_at) VALUES('publication','owner',?,'actor','Synthetic','',1,0,1,'[]',0,?)`, base.ID, now())
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO thought_published_articles(publication_id,note_id,visibility,active,revision) VALUES('publication',?,'public',1,0)`, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	trashed, err := store.TransitionNote(ctx, "owner", parent.ID, "trash-once", 0, 4, "trash", false, context.Context.Err)
	if err != nil || trashed.Deleted == nil || trashed.Revision != 1 {
		t.Fatal(trashed.Revision, err)
	}
	reparented, err := store.GetNote(ctx, "owner", child.ID)
	if err != nil || reparented.ParentID != nil || reparented.Revision != 1 {
		t.Fatal("children were not reparented atomically", err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_published_articles WHERE active=1") != 0 {
		t.Fatal("trash retained article publication")
	}
	restored, err := store.TransitionNote(ctx, "owner", parent.ID, "restore-once", 1, 5, "restore", false, context.Context.Err)
	if err != nil || restored.Deleted != nil || restored.Revision != 2 {
		t.Fatal(restored.Revision, err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_published_articles WHERE active=1") != 0 {
		t.Fatal("restore silently expanded publication access")
	}
	if _, err := store.TransitionNote(ctx, "owner", base.HomeID, "delete-home", 0, 6, "trash", false, context.Context.Err); err == nil {
		t.Fatal("home deleted independently")
	}
	if _, err := store.TransitionKnowledge(ctx, "owner", base.ID, "trash-library", 6, false, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetNote(ctx, "owner", parent.ID); err == nil {
		t.Fatal("trashed library still exposes private notes")
	}
	if _, err := store.TransitionKnowledge(ctx, "owner", base.ID, "restore-library", 7, true, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetNote(ctx, "owner", parent.ID); err != nil {
		t.Fatal("restored library lost original notes", err)
	}
}
func TestHistoryRestoreAppendsSnapshotAndPurgeProtectsUnknownExternalSync(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	note, err := store.CreateNote(ctx, "owner", "note", noteBody(t, base.ID, 0, nil), Author{ID: "actor", Name: "Author"}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	history, err := store.History(ctx, "owner", note.ID, nil, 30)
	if err != nil || len(history.Items) != 1 {
		t.Fatal(history, err)
	}
	restored, err := store.RestoreHistory(ctx, "owner", note.ID, history.Items[0].ID, "restore-history", 0, Author{ID: "actor", Name: "Author"}, context.Context.Err)
	if err != nil || restored.Revision != 1 {
		t.Fatal(restored.Revision, err)
	}
	history, err = store.History(ctx, "owner", note.ID, nil, 1)
	if err != nil || history.NextCursor == nil || history.Items[0].Source != "restore" {
		t.Fatal("restore or history pagination failed", history, err)
	}
	detail, err := store.HistoryDetail(ctx, "owner", note.ID, history.Items[0].ID)
	if err != nil || detail.Previous == nil {
		t.Fatal("history detail lost previous snapshot", err)
	}
	trashed, err := store.TransitionNote(ctx, "owner", note.ID, "trash", 1, 1, "trash", false, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO thought_sync_tasks(id,owner_user_id,note_id,binding_id,binding_revision,connection_id,connection_revision,target_key,actor,note_revision,status,content,remote,checkpoint,message,created_at,updated_at) VALUES('task','owner',?,'binding',0,'connection',0,'target','{}',0,'needs_review','{}','{}','{}','',?,?)`, note.ID, now(), now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.TransitionNote(ctx, "owner", note.ID, "purge-blocked", trashed.Revision, 2, "purge", false, context.Context.Err); err == nil {
		t.Fatal("unknown external sync was discarded")
	}
	current, err := store.GetKnowledge(ctx, "owner", base.ID)
	if err != nil || current.Revision != 2 {
		t.Fatal("failed purge consumed directory CAS", err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE thought_sync_tasks SET status='completed' WHERE id='task'"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TransitionNote(ctx, "owner", note.ID, "purge-confirmed", trashed.Revision, 2, "purge", false, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetNote(ctx, "owner", note.ID); err == nil {
		t.Fatal("purged note survived")
	}
	if rows(t, db, "SELECT count(*) FROM thought_note_history WHERE note_id='"+note.ID+"'") != 0 {
		t.Fatal("purge retained owned history rows")
	}
}

func TestKnowledgeTransitionWithoutPublicationKeepsOriginalReceipt(t *testing.T) {
	store, _, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	trash := func(owner string, refresh func(context.Context) error) (KnowledgeBase, error) {
		return store.TransitionKnowledge(ctx, owner, base.ID, "remove", base.Revision, false, refresh)
	}
	if _, err := trash("owner", nil); err == nil {
		t.Fatal("missing authorization accepted")
	}
	if _, err := trash("other", context.Context.Err); err == nil {
		t.Fatal("foreign deletion accepted")
	}
	deleted, err := trash("owner", context.Context.Err)
	if err != nil || deleted.Deleted == nil || deleted.Revision != base.Revision+1 {
		t.Fatal("trash", err)
	}
	restored, err := store.TransitionKnowledge(ctx, "owner", base.ID, "restore", deleted.Revision, true, context.Context.Err)
	if err != nil || restored.Deleted != nil || restored.Revision != deleted.Revision+1 {
		t.Fatal("restore", err)
	}
	if saved, err := trash("owner", nil); err == nil || saved.ID != "" {
		t.Fatal("receipt without authorization")
	}
	if saved, err := trash("owner", context.Context.Err); err != nil || saved.Deleted == nil || *saved.Deleted != *deleted.Deleted || saved.Revision != deleted.Revision {
		t.Fatal("changed receipt", err)
	}
	if current, err := store.GetKnowledge(ctx, "owner", base.ID); err != nil || current.Revision != restored.Revision {
		t.Fatal("receipt re-applied trash", err)
	}
}
