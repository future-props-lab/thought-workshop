package storage

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
)

func TestCheckpointCASDoesNotChangeNoteAndPreferencesArePersonal(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	note, err := store.CreateNote(ctx, "owner", "note", noteBody(t, base.ID, 0, nil), Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	histories, err := store.History(ctx, "owner", note.ID, nil, 30)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"name": "  Stable checkpoint  ", "history_id": histories.Items[0].ID, "expected_note_revision": 0.0})
	body, err := knowledgetools.DecodeCheckpoint(raw)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, err := store.CreateCheckpoint(ctx, "owner", note.ID, "checkpoint-once", body)
	if err != nil || checkpoint.Name != "Stable checkpoint" {
		t.Fatal(checkpoint, err)
	}
	again, err := store.CreateCheckpoint(ctx, "owner", note.ID, "checkpoint-once", body)
	if err != nil || again.ID != checkpoint.ID {
		t.Fatal("duplicate checkpoint", again, err)
	}
	current, err := store.GetNote(ctx, "owner", note.ID)
	if err != nil || current.Revision != 0 {
		t.Fatal("checkpoint changed note revision", current, err)
	}
	title := "Renamed"
	renamed, err := store.ChangeCheckpoint(ctx, "owner", note.ID, checkpoint.ID, "rename", 0, &title)
	if err != nil || renamed.Revision != 1 {
		t.Fatal(renamed, err)
	}
	if _, err := store.ChangeCheckpoint(ctx, "owner", note.ID, checkpoint.ID, "stale", 0, &title); err == nil {
		t.Fatal("stale checkpoint rename")
	}
	if _, err := store.Checkpoints(ctx, "foreign", note.ID); err == nil {
		t.Fatal("foreign checkpoint access")
	}
	if _, err := store.ChangeCheckpoint(ctx, "owner", note.ID, checkpoint.ID, "delete", 1, nil); err != nil {
		t.Fatal(err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_checkpoints") != 0 {
		t.Fatal("checkpoint survived delete")
	}
	filter, err := knowledgetools.DecodeFilter([]byte(`{"name":" Favorites ","criteria":{"favorite":true}}`), false)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := store.SaveFilter(ctx, "owner", "user-a", "", "filter-create", filter)
	if err != nil || saved.Name != "Favorites" {
		t.Fatal(saved, err)
	}
	private, err := store.Filters(ctx, "owner", "user-b")
	if err != nil || len(private) != 0 {
		t.Fatal("filter crossed member boundary", private, err)
	}
	if err := store.DeleteFilter(ctx, "owner", "user-b", saved.ID, "foreign-delete", 0); err == nil {
		t.Fatal("another member deleted a personal filter")
	}
	replacement, err := knowledgetools.DecodeFilter([]byte(`{"name":"Changed","criteria":{"query":"中文"},"expected_revision":0}`), true)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := store.SaveFilter(ctx, "owner", "user-a", saved.ID, "save-filter", replacement)
	if err != nil || changed.Revision != 1 {
		t.Fatal(changed, err)
	}
	if _, err := store.SaveFilter(ctx, "owner", "user-a", saved.ID, "stale-filter", replacement); err == nil {
		t.Fatal("stale personal filter save")
	}
	if err := store.DeleteFilter(ctx, "owner", "user-a", saved.ID, "delete-filter", 1); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteFilter(ctx, "owner", "user-a", saved.ID, "delete-filter", 1); err != nil {
		t.Fatal("delete receipt replay", err)
	}
	reading, err := knowledgetools.DecodeReading([]byte(`{"resource_id":"` + note.ID + `","title":"Untrusted display title","position":{"note_revision":0.0,"ratio":0.75}}`))
	if err != nil {
		t.Fatal(err)
	}
	read, err := store.RecordReading(ctx, "owner", "user-a", reading)
	if err != nil || read.Title != note.Title || read.Position.Ratio != 0.75 {
		t.Fatal("reading title must be authoritative", read, err)
	}
	absent, err := store.Reading(ctx, "owner", "user-b", note.ID)
	if err != nil || absent != nil {
		t.Fatal("reading crossed member boundary", absent, err)
	}
	reading.Position.Ratio = 0.25
	if _, err := store.RecordReading(ctx, "owner", "user-a", reading); err != nil {
		t.Fatal(err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_reading_states") != 1 {
		t.Fatal("reading activity inserted duplicates")
	}
	reading.Resource = "official/guide/intro"
	reading.Title = "Official intro"
	if _, err := store.RecordReading(ctx, "owner", "user-a", reading); err != nil {
		t.Fatal(err)
	}
	reading.Resource = "official/../../private"
	if _, err := store.RecordReading(ctx, "owner", "user-a", reading); err == nil {
		t.Fatal("invalid official resource")
	}
	if _, err := db.Exec("UPDATE thought_notes SET deleted_at=? WHERE id=?", now(), note.ID); err != nil {
		t.Fatal(err)
	}
	recent, err := store.RecentReading(ctx, "owner", "user-a")
	if err != nil || len(recent) != 1 || recent[0].Resource != "official/guide/intro" {
		t.Fatal("inactive note leaked into recent", recent, err)
	}
}

func TestSearchReferencesBacklinksAndSnippetPreserveScope(t *testing.T) {
	store, _, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	create := func(request, title, text string, parent *string, tags []string) Note {
		t.Helper()
		current, err := store.GetKnowledge(ctx, "owner", base.ID)
		if err != nil {
			t.Fatal(err)
		}
		body := noteBody(t, base.ID, current.Revision, map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text}}}}})
		body.Title = title
		body.ParentID = parent
		body.Tags = tags
		note, err := store.CreateNote(ctx, "owner", request, body, Author{}, context.Context.Err)
		if err != nil {
			t.Fatal(err)
		}
		return note
	}
	parent := create("parent", "Parent", "Parent body", nil, nil)
	bodyHit := create("body", "Body match", strings.Repeat("前", 100)+"Token 中文 %_"+strings.Repeat("后", 300), &parent.ID, nil)
	tagHit := create("tag", "Tag match", "Other", nil, []string{"Token"})
	titleHit := create("title", "Token title", "Other", nil, nil)
	found, err := store.Search(ctx, "owner", knowledgetools.Criteria{Query: " Token "}, 0, 40)
	if err != nil || found.Total != 3 || found.Items[0].ID != titleHit.ID || found.Items[1].ID != tagHit.ID || found.Items[2].ID != bodyHit.ID {
		t.Fatal("ranked search", found, err)
	}
	hit := found.Items[2]
	if len(hit.Path) != 1 || hit.Path[0] != "Parent" || !strings.HasPrefix(hit.Snippet, "…") || !strings.HasSuffix(hit.Snippet, "…") || !strings.Contains(hit.Snippet, "Token") {
		t.Fatal("ancestor path/snippet", hit)
	}
	found, err = store.Search(ctx, "owner", knowledgetools.Criteria{Query: "%_"}, 0, 40)
	if err != nil || found.Total != 1 {
		t.Fatal("literal substring escaped incorrectly", found, err)
	}
	found, err = store.Search(ctx, "foreign", knowledgetools.Criteria{Query: "Token"}, 0, 40)
	if err != nil || found.Total != 0 {
		t.Fatal("foreign search", found, err)
	}
	resolved, err := store.ResolveReferences(ctx, "owner", []string{bodyHit.ID, "missing", bodyHit.ID})
	if err != nil || len(resolved) != 2 || !resolved[0].Available || resolved[1].Available || resolved[1].Knowledge != nil {
		t.Fatal("reference resolution", resolved, err)
	}
	current, err := store.GetKnowledge(ctx, "owner", base.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"knowledge_base_id": base.ID, "expected_knowledge_revision": current.Revision, "document": map[string]any{"type": "doc", "content": []any{map[string]any{"type": "documentCard", "attrs": map[string]any{"noteId": bodyHit.ID}}}}})
	reference, err := document.ParseNote("ThoughtNoteCreate", raw)
	if err != nil {
		t.Fatal(err)
	}
	linked, err := store.CreateNote(ctx, "owner", "linked", reference, Author{}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	backlinks, err := store.Backlinks(ctx, "owner", bodyHit.ID, 0, 40)
	if err != nil || len(backlinks) != 1 || backlinks[0].ID != linked.ID {
		t.Fatal("indexed backlinks", backlinks, err)
	}
	if _, err := store.Backlinks(ctx, "foreign", bodyHit.ID, 0, 40); err == nil {
		t.Fatal("cross-account backlink lookup")
	}
	if _, err := knowledgetools.DecodeFilter([]byte(`{"name":"  ","criteria":{}}`), false); err == nil {
		t.Fatal("blank filter name")
	}
	if _, err := knowledgetools.DecodeReading([]byte(`{"resource_id":"id","title":"title","position":{"ratio":1.1}}`)); err == nil {
		t.Fatal("invalid reading position")
	}
	if _, err := store.Search(ctx, "owner", knowledgetools.Criteria{}, -1, 40); err == nil {
		t.Fatal("invalid search offset")
	} else if public, ok := err.(*fault.Error); !ok || public.Status != 422 {
		t.Fatal(err)
	}
}
