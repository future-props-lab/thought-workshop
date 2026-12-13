package storage

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

func TestCommunityEmbeddedTableRequiresIndependentTargetArticleGrant(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	target, table := tableFixture(t, store)
	owner, member, reader := communityAccess("owner", "admin"), communityAccess("member", "user"), communityAccess("reader", "user")
	record := multitable.Record{ID: "shared-row", Position: 0, Values: map[string]any{table.Fields[0].ID: "Shared data"}}
	if _, err := store.ApplyTables(ctx, "owner", target.ID, "seed", tableBatch(t, 0, multitable.Operation{Op: "records.put", TableID: table.ID, Records: []multitable.Record{record}}), Author{}, nil); err != nil {
		t.Fatal(err)
	}
	targetConfig, err := store.PublishCommunity(ctx, owner, target.KnowledgeID, "target-pub", parsePublish(t, 0, []map[string]any{articleSetting(target.ID, "members", 0, map[string]any{"username": "member", "role": "edit"})}, nil))
	if err != nil {
		t.Fatal(err)
	}
	targetPub := targetConfig.Publication.ID
	libraryBody, err := document.ParseKnowledge([]byte(`{"title":"Parent library"}`), false)
	if err != nil {
		t.Fatal(err)
	}
	parentBase, err := store.CreateKnowledge(ctx, "owner", "parent-library", libraryBody, Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	embed := map[string]any{"type": "doc", "content": []any{map[string]any{"type": "multitableView", "attrs": map[string]any{"noteId": target.ID, "tableId": table.ID, "viewId": table.Views[0].ID}}}}
	parent, err := store.CreateNote(ctx, "owner", "parent-document", noteBody(t, parentBase.ID, 0, embed), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	unrelated, err := store.CreateNote(ctx, "owner", "unrelated-document", noteBody(t, parentBase.ID, 1, nil), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	parentConfig, err := store.PublishCommunity(ctx, owner, parentBase.ID, "parent-pub", parsePublish(t, 0, []map[string]any{articleSetting(parent.ID, "public", 0), articleSetting(unrelated.ID, "public", 0)}, nil))
	if err != nil {
		t.Fatal(err)
	}
	parentPub := parentConfig.Publication.ID
	if _, err := store.CommunityTableStructure(ctx, reader, parentPub, target.ID, parent.ID); err == nil {
		t.Fatal("visible embed inherited access to a private target table")
	}
	structure, err := store.CommunityTableStructure(ctx, member, parentPub, target.ID, parent.ID)
	if err != nil || structure.Publication == nil || *structure.Publication != targetPub || structure.Role != "edit" {
		t.Fatal("embedded table did not retain its own publication/role", structure, err)
	}
	if _, err := store.CommunityTableStructure(ctx, member, parentPub, target.ID, unrelated.ID); err == nil {
		t.Fatal("unrelated parent opened a target table")
	}
	page, err := store.CommunityTableRecords(ctx, member, parentPub, target.ID, table.ID, parent.ID, multitable.Query{Limit: 100})
	if err != nil || page.Total != 1 || page.Items[0].Values[table.Fields[0].ID] != "Shared data" {
		t.Fatal(page, err)
	}
	if _, err := store.CommunityPermissions(ctx, owner, targetPub, "grant-reader", parsePermissions(t, []map[string]any{articleSetting(target.ID, "members", 1, map[string]any{"username": "member", "role": "edit"}, map[string]any{"username": "reader", "role": "read"})})); err != nil {
		t.Fatal(err)
	}
	structure, err = store.CommunityTableStructure(ctx, reader, parentPub, target.ID, parent.ID)
	if err != nil || structure.CanEdit || structure.Role != "read" {
		t.Fatal("read-only table role", structure, err)
	}
	if _, err := store.CommunityTableConversion(ctx, reader, parentPub, target.ID, parent.ID, table); err == nil {
		t.Fatal("read-only viewer ran editor conversion preview")
	}
	record.Values[table.Fields[0].ID] = "Edited community row"
	batch := tableBatch(t, 1, multitable.Operation{Op: "records.put", TableID: table.ID, Records: []multitable.Record{record}})
	edited, err := store.ApplyCommunityTables(ctx, member, parentPub, target.ID, parent.ID, "edit-once", batch, Author{ID: "member"})
	if err != nil || edited.Structure.Revision != 2 || edited.Structure.Role != "edit" || edited.Structure.Publication == nil || *edited.Structure.Publication != targetPub {
		t.Fatal(edited, err)
	}
	replayed, err := store.ApplyCommunityTables(ctx, member, parentPub, target.ID, parent.ID, "edit-once", batch, Author{})
	if err != nil || !multitable.Equal(edited, replayed) {
		t.Fatal("community table receipt replay", replayed, err)
	}
	if _, err := store.ApplyCommunityTables(ctx, reader, parentPub, target.ID, parent.ID, "read-only-write", tableBatch(t, 2, multitable.Operation{Op: "records.delete", TableID: table.ID, IDs: []string{record.ID}}), Author{}); err == nil {
		t.Fatal("read-only viewer changed table records")
	}
	// A new table reference may target only visible articles of the target
	// publication; visibility of its embedding parent is a separate grant.
	candidate := table
	candidate.Fields = append(candidate.Fields, multitable.Field{ID: "links", Name: "Link", Type: "note", Position: 4, Options: []multitable.Option{}})
	record.Values["links"] = []string{parent.ID}
	if _, err := store.ApplyCommunityTables(ctx, member, parentPub, target.ID, parent.ID, "cross-publication-link", tableBatch(t, 2, multitable.Operation{Op: "table.put", Table: &candidate}, multitable.Operation{Op: "records.put", TableID: table.ID, Records: []multitable.Record{record}}), Author{}); err == nil {
		t.Fatal("embedding parent broadened editable table note-reference scope")
	}
	if _, err := store.CommunityPermissions(ctx, owner, targetPub, "revoke-editor", parsePermissions(t, []map[string]any{articleSetting(target.ID, "members", 2, map[string]any{"username": "reader", "role": "read"})})); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyCommunityTables(ctx, member, parentPub, target.ID, parent.ID, "edit-once", batch, Author{}); err == nil {
		t.Fatal("cached table write bypassed revoked article grant")
	}
	if rows(t, db, "SELECT count(*) FROM thought_data_changes") != 3 {
		t.Fatal("community table edits duplicated history or changed data after denial")
	}
}

func TestCommunityTableRevocationAfterPreparationDoesNotCommit(t *testing.T) {
	store, db, files := fixture(t)
	ctx := context.Background()
	note, table := tableFixture(t, store)
	owner, member := communityAccess("owner", "admin"), communityAccess("member", "user")
	config, err := store.PublishCommunity(ctx, owner, note.KnowledgeID, "publish", parsePublish(t, 0, []map[string]any{articleSetting(note.ID, "members", 0, map[string]any{"username": "member", "role": "edit"})}, nil))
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
	raw, _ := json.Marshal(map[string]any{"expected_revision": 0, "operations": []any{map[string]any{"op": "records.put", "table_id": table.ID, "records": []any{map[string]any{"id": "blocked-row", "position": 0, "values": map[string]any{table.Fields[0].ID: "Must not commit"}}}}}})
	batch, err := multitable.DecodeBatch(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyCommunityTables(ctx, member, pub, note.ID, "", "racing-write", batch, Author{}); err == nil {
		t.Fatal("table committed after article revocation")
	}
	current, err := store.GetNote(ctx, "owner", note.ID)
	if err != nil || current.Revision != 0 || rows(t, db, "SELECT count(*) FROM thought_data_records") != 0 || rows(t, db, "SELECT count(*) FROM thought_data_changes") != 1 || rows(t, files, "SELECT count(*) FROM asset_prepared_pins") != 0 {
		t.Fatal("revoked table write partially committed", current, err)
	}
}
