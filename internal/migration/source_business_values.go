package migration

import (
	"encoding/json"
	"sort"

	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

// ReadStored preserves historical node schemas. Only Source's declared image,
// attachment, canvas-image and note-reference slots carry references; arbitrary
// text, URLs, remote tokens and UUID-looking metadata never do.
func (s *selector) doc(v any, field string) ([]string, error) {
	if v == nil {
		return nil, ErrSourceBusiness
	}
	raw, e := json.Marshal(v)
	if e != nil {
		return nil, ErrSourceBusiness
	}
	d, e := document.ReadStored(raw)
	if e != nil {
		return nil, ErrSourceBusiness
	}
	var walk func(map[string]any) error
	walk = func(n map[string]any) error {
		kind, _ := n["type"].(string)
		a, e := sourceObject(n["attrs"])
		if e != nil {
			return e
		}
		switch kind {
		case "image", "attachment":
			id, ok := a["assetId"].(string)
			if !ok || !sourceID(id) {
				return ErrSourceBusiness
			}
		case "canvas":
			scene, e := sourceObject(a["scene"])
			if e != nil {
				return e
			}
			items, e := sourceArray(scene["elements"])
			if e != nil {
				return e
			}
			for _, v := range items {
				m, e := sourceObject(v)
				if e != nil {
					return e
				}
				if m["kind"] == "image" {
					id, ok := m["assetId"].(string)
					if !ok || !sourceID(id) {
						return ErrSourceBusiness
					}
				}
			}
		case "documentReference", "documentCard", "documentDirectory", "multitableView":
			if a["kind"] == nil || a["kind"] == "note" {
				key := "noteId"
				if kind == "documentDirectory" {
					key = "parentId"
				}
				if e = s.noteRef(a[key], field+".content[].attrs."+key); e != nil {
					return e
				}
			}
		}
		children, e := sourceArray(n["content"])
		if e != nil {
			return e
		}
		for _, v := range children {
			child, e := sourceObject(v)
			if e != nil {
				return e
			}
			if e = walk(child); e != nil {
				return e
			}
		}
		return nil
	}
	if e = walk(d.Value); e != nil {
		return nil, e
	}
	images, files := d.Files()
	ids := append(images, files...)
	sort.Strings(ids)
	for _, id := range ids {
		if e = s.emit("asset", id, field); e != nil {
			return nil, e
		}
	}
	return ids, nil
}
func (s *selector) snapshot(v any, field string) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	raw, e := json.Marshal(v)
	if e != nil {
		return nil, ErrSourceBusiness
	}
	state, e := multitable.DecodeSnapshot(raw)
	if e != nil {
		return nil, ErrSourceBusiness
	}
	return s.tableState(state, field)
}
func (s *selector) tableState(state multitable.Snapshot, field string) ([]string, error) {
	// Source storage.asset_ids reads only attachment-typed record cells. Field
	// defaults/view filters/options are retained configuration, not original grants.
	for _, t := range state.Tables {
		for _, f := range t.Fields {
			if f.Type != "attachment" {
				continue
			}
			for _, r := range state.Records[t.ID] {
				if e := checkIDs(r.Values[f.ID]); e != nil {
					return nil, e
				}
			}
		}
	}
	ids := state.AssetIDs()
	for _, id := range ids {
		if e := s.emit("asset", id, field); e != nil {
			return nil, e
		}
	}
	for _, id := range state.NoteIDs() {
		if e := s.noteRef(id, field+".note_cells"); e != nil {
			return nil, e
		}
	}
	return ids, nil
}
func checkIDs(v any) error {
	if v == nil {
		return nil
	}
	switch a := v.(type) {
	case []string:
		for _, id := range a {
			if !sourceID(id) {
				return ErrSourceBusiness
			}
		}
	case []any:
		for _, v := range a {
			id, ok := v.(string)
			if !ok || !sourceID(id) {
				return ErrSourceBusiness
			}
		}
	default:
		return ErrSourceBusiness
	}
	return nil
}
func (s *selector) projectResult(m map[string]any, expected string) error {
	id, ok := m["id"].(string)
	if !ok || !sourceID(id) || id != expected {
		return ErrSourceBusiness
	}
	if e := s.scope("note", id, true); e != nil {
		return e
	}
	if book, ok := m["knowledge_base_id"].(string); ok {
		if actual, exists := s.index["knowledge-base:"+book]; exists && actual.owner != s.owner {
			return ErrSourceBusiness
		}
	}
	_, e := s.doc(m["document"], "result.document")
	return e
}
func (s *selector) importResult(m map[string]any) error {
	for _, spec := range []struct{ key, kind string }{{"note_ids", "note"}, {"knowledge_base_ids", "knowledge-base"}} {
		a, e := sourceArray(m[spec.key])
		if e != nil {
			return e
		}
		for _, v := range a {
			id, ok := v.(string)
			if !ok || !sourceID(id) {
				return ErrSourceBusiness
			}
			if existing, ok := s.index[spec.kind+":"+id]; ok && existing.owner != s.owner {
				return ErrSourceBusiness
			}
			if e = s.emit("imported_"+spec.kind, id, "result."+spec.key); e != nil {
				return e
			}
		}
	}
	return nil
}
func (s *selector) syncContent(v any, field string) error {
	m, e := sourceObject(v)
	if e != nil {
		return e
	}
	if e = s.ids(m["asset_ids"], field+".asset_ids"); e != nil {
		return e
	}
	var walk func(any) error
	walk = func(v any) error {
		a, e := sourceArray(v)
		if e != nil {
			return e
		}
		for _, v := range a {
			node, e := sourceObject(v)
			if e != nil {
				return e
			}
			if node["kind"] == "image" {
				if e = s.asset(node["asset_id"], field+".nodes[].asset_id"); e != nil {
					return e
				}
			}
			if node["kind"] == "table" {
				rows, e := sourceArray(node["rows"])
				if e != nil {
					return e
				}
				for _, row := range rows {
					cells, e := sourceArray(row)
					if e != nil {
						return e
					}
					for _, cell := range cells {
						if e = walk(cell); e != nil {
							return e
						}
					}
				}
			}
		}
		return nil
	}
	return walk(m["nodes"])
}
func (s *selector) syncCheckpoint(m map[string]any) error {
	for _, spec := range []struct {
		value any
		field string
	}{{m, "checkpoint"}, {m["progress"], "checkpoint.progress"}} {
		state, e := sourceObject(spec.value)
		if e != nil {
			return e
		}
		images, e := sourceObject(state["images"])
		if e != nil {
			return e
		}
		keys := []string{}
		for key := range images {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if e = s.asset(images[key], spec.field+".images.*"); e != nil {
				return e
			}
		}
	}
	payload, e := sourceObject(m["payload"])
	if e != nil {
		return e
	}
	if e = s.syncContent(payload["content"], "checkpoint.payload.content"); e != nil {
		return e
	}
	assets, e := sourceArray(payload["asset_manifest"])
	if e != nil {
		return e
	}
	for _, v := range assets {
		a, e := sourceObject(v)
		if e != nil {
			return e
		}
		if e = s.asset(a["id"], "checkpoint.payload.asset_manifest[].id"); e != nil {
			return e
		}
	}
	for _, key := range []string{"intent_id", "staging"} {
		if v := m[key]; v != nil {
			id, ok := v.(string)
			if !ok {
				return ErrSourceBusiness
			}
			kind := "integrations_sync_intent"
			if key == "staging" {
				kind = "sync_staging_token"
			}
			if e = s.emit(kind, id, "checkpoint."+key); e != nil {
				return e
			}
		}
	}
	// remote, tokens, replaced, actor and vendor response bodies remain opaque
	// history; never derive credentials or new action authority from them.
	return nil
}
func (s *selector) referenceChange(m map[string]any) error {
	kind, _ := m["resource_kind"].(string)
	id, _ := m["resource_id"].(string)
	switch kind {
	case "note", "knowledge-base", "publication", "template", "history", "sync":
		if e := s.scope(kind, id, true); e != nil {
			return e
		}
	default:
		s.unresolved("reference_scope_unknown")
	}
	allowed := map[string]bool{"request_id": true, "resource_kind": true, "resource_id": true, "expected_resource_revision": true, "asset_ids": true, "metadata_asset_ids": true, "carried_asset_ids": true}
	for k, v := range m {
		if !allowed[k] && v != nil {
			s.unresolved("reference_extension_unknown")
		}
	}
	for _, field := range []string{"asset_ids", "metadata_asset_ids", "carried_asset_ids"} {
		if e := s.ids(m[field], "change."+field); e != nil {
			return e
		}
	}
	return nil
}
func (s *selector) row(row map[string]any) error {
	s.kind, s.id = "", ""
	s.historical = true
	s.archived = false
	// Resolve fixed child ownership before interpreting any JSON. Missing true FK
	// parents fail; explicit-owner no-FK history can have a legitimately absent
	// note/binding and is retained as Archived.
	if note := sourceText(row["note_id"]); note != "" {
		if e := s.scope("note", note, s.table == "thought_sync_tasks"); e != nil {
			return e
		}
	}
	if table := sourceText(row["table_id"]); table != "" {
		p, e := s.parent("table", table)
		if e != nil || p.owner != s.owner {
			return ErrSourceBusiness
		}
		if e = s.scope("note", p.note, false); e != nil {
			return e
		}
	}
	if task := sourceText(row["task_id"]); task != "" {
		if e := s.scope("sync", task, false); e != nil {
			return e
		}
	}
	if template := sourceText(row["template_id"]); template != "" {
		if e := s.scope("template", template, false); e != nil {
			return e
		}
	}
	switch s.table {
	case "thought_knowledge_bases":
		if e := s.scope("knowledge-base", sourceText(row["id"]), false); e != nil {
			return e
		}
		s.historical = false
		if e := s.emit("resource", s.id, "id"); e != nil {
			return e
		}
		if e := s.noteRef(row["home_note_id"], "home_note_id"); e != nil {
			return e
		}
		return s.asset(row["cover_asset_id"], "cover_asset_id")
	case "thought_notes":
		if e := s.scope("note", sourceText(row["id"]), false); e != nil {
			return e
		}
		s.historical = false
		if e := s.emit("resource", s.id, "id"); e != nil {
			return e
		}
		v, e := sourceValue(row, "document")
		if e != nil {
			return e
		}
		ids, e := s.doc(v, "document")
		if e != nil {
			return e
		}
		s.verifyPins("note:"+s.id, ids, true)
		for _, key := range []string{"tags"} {
			if _, e = sourceValue(row, key); e != nil {
				return e
			}
		}
	case "thought_note_history":
		if e := s.scope("history", sourceText(row["id"]), false); e != nil {
			return e
		}
		v, e := sourceValue(row, "document")
		if e != nil {
			return e
		}
		ids, e := s.doc(v, "document")
		if e != nil {
			return e
		}
		s.verifyPins("history:"+s.id, ids, true)
		_, e = sourceValue(row, "tags")
		return e
	case "thought_templates":
		if e := s.scope("template", sourceText(row["id"]), false); e != nil {
			return e
		}
		s.historical = false
		v, e := sourceValue(row, "document")
		if e != nil {
			return e
		}
		ids, e := s.doc(v, "document")
		if e != nil {
			return e
		}
		v, e = sourceValue(row, "multitable")
		if e != nil {
			return e
		}
		more, e := s.snapshot(v, "multitable")
		if e != nil {
			return e
		}
		s.verifyPins("template:"+s.id, append(ids, more...), true)
		_, e = sourceValue(row, "tags")
		return e
	case "thought_note_assets", "thought_history_assets", "thought_template_assets", "thought_data_assets", "thought_sync_assets", "thought_community_uploads":
		if s.table == "thought_history_assets" {
			if e := s.scope("history", sourceText(row["history_id"]), false); e != nil {
				return e
			}
		}
		if s.table == "thought_community_uploads" {
			if e := s.emit("identity_reference", sourceText(row["user_id"]), "user_id"); e != nil {
				return e
			}
		}
		return s.asset(row["asset_id"], "asset_id")
	case "thought_checkpoints":
		h, e := s.parent("history", sourceText(row["history_id"]))
		if e != nil || h.owner != s.owner || h.note != sourceText(row["note_id"]) {
			return ErrSourceBusiness
		}
		return s.emit("history_reference", sourceText(row["history_id"]), "history_id")
	case "thought_document_references":
		return s.noteRef(row["target_id"], "target_id")
	case "thought_data_tables":
		_, e := sourceValue(row, "groups")
		return e // grouping references field IDs, not files
	case "thought_data_fields":
		for _, key := range []string{"options", "config"} {
			if _, e := sourceValue(row, key); e != nil {
				return e
			}
		} // choices/defaults/formulas are metadata, not pins
	case "thought_data_views":
		_, e := sourceValue(row, "config")
		return e // typed field filters/colours, no original fetch
	case "thought_data_records":
		m, e := sourceMap(row, "values")
		if e != nil {
			return e
		}
		keys := []string{}
		for key := range m {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			f, ok := s.index["field:"+key]
			if !ok {
				s.unresolved("record_field_missing")
				continue
			}
			if f.owner != s.owner || f.table != sourceText(row["table_id"]) {
				return ErrSourceBusiness
			}
			switch f.fieldType {
			case "attachment":
				if e = checkIDs(m[key]); e != nil {
					return e
				}
				if e = s.ids(m[key], "values.attachment"); e != nil {
					return e
				}
				a, _ := sourceArray(m[key])
				ids := []string{}
				for _, v := range a {
					ids = append(ids, v.(string))
				}
				s.verifyPins("data:"+s.id, ids, false)
			case "note":
				a, e := sourceArray(m[key])
				if e != nil {
					return e
				}
				for _, v := range a {
					if e = s.noteRef(v, "values.note"); e != nil {
						return e
					}
				}
			}
		}
	case "thought_data_changes":
		return s.dataHistory(row)
	case "thought_publications":
		if e := s.scope("publication", sourceText(row["id"]), false); e != nil {
			return e
		}
		if _, e := sourceValue(row, "editable_platform_roles"); e != nil {
			return e
		}
		if e := s.emit("identity_reference", sourceText(row["publisher_id"]), "publisher_id"); e != nil {
			return e
		}
		return s.asset(row["cover_asset_id"], "cover_asset_id")
	case "thought_published_articles", "thought_article_members":
		p, e := s.parent("publication", sourceText(row["publication_id"]))
		n, e2 := s.parent("note", sourceText(row["note_id"]))
		if e != nil || e2 != nil || p.owner != s.owner || n.owner != s.owner || p.book != n.book {
			return ErrSourceBusiness
		}
		if e = s.emit("publication_reference", sourceText(row["publication_id"]), "publication_id"); e != nil {
			return e
		}
		if s.table == "thought_article_members" {
			return s.emit("identity_reference", sourceText(row["user_id"]), "user_id")
		}
	case "thought_official_sources":
		return s.emit("official_source_binding", sourceText(row["note_id"]), "note_id") // library/document keys preserved, no admin grant
	case "thought_official_import_receipts", "thought_archive_imports":
		m, e := sourceMap(row, "result")
		if e != nil {
			return e
		}
		if e = s.importResult(m); e != nil {
			return e
		}
		if s.table == "thought_archive_imports" {
			return s.emit("assets_archive_batch", sourceText(row["batch_id"]), "batch_id")
		}
		return s.emit("identity_reference", sourceText(row["user_id"]), "user_id")
	case "thought_community_upload_intents":
		scope, e := sourceMap(row, "scope")
		if e != nil {
			return e
		}
		if scope["owner_id"] != s.owner {
			return ErrSourceBusiness
		}
		id, ok := scope["note_id"].(string)
		if !ok {
			return ErrSourceBusiness
		}
		if e = s.scope("note", id, true); e != nil {
			return e
		}
		pub, ok := scope["publication_id"].(string)
		if !ok {
			return ErrSourceBusiness
		}
		if p, exists := s.index["publication:"+pub]; exists && p.owner != s.owner {
			return ErrSourceBusiness
		}
		if e = s.emit("publication_reference", pub, "scope.publication_id"); e != nil {
			return e
		}
		if actor, ok := scope["actor_id"].(string); ok {
			if e = s.emit("identity_reference", actor, "scope.actor_id"); e != nil {
				return e
			}
		}
		m, e := sourceMap(row, "result")
		if e != nil {
			return e
		}
		if e = s.asset(m["asset_id"], "result.asset_id"); e != nil {
			return e
		}
		return s.emit("assets_archive_batch", sourceText(row["batch_id"]), "batch_id")
	case "thought_upload_intents":
		if _, e := sourceMap(row, "descriptor"); e != nil {
			return e
		}
		m, e := sourceMap(row, "result")
		if e != nil {
			return e
		}
		if e = s.asset(m["asset_id"], "result.asset_id"); e != nil {
			return e
		}
		return s.emit("upload_staging_receipt", sourceText(row["request_id"]), "request_id")
	case "thought_sync_bindings":
		if e := s.scope("binding", sourceText(row["id"]), false); e != nil {
			return e
		}
		return s.emit("integration_connection", sourceText(row["connection_id"]), "connection_id")
	case "thought_sync_tasks":
		noteArchived := s.archived
		if e := s.scope("sync", sourceText(row["id"]), false); e != nil {
			return e
		}
		s.archived = noteArchived
		for _, field := range []string{"actor", "remote"} {
			if _, e := sourceMap(row, field); e != nil {
				return e
			}
		}
		m, e := sourceMap(row, "content")
		if e != nil {
			return e
		}
		if e = s.syncContent(m, "content"); e != nil {
			return e
		}
		a, e := sourceArray(m["asset_ids"])
		if e != nil {
			return e
		}
		ids := []string{}
		for _, v := range a {
			id, ok := v.(string)
			if !ok {
				return ErrSourceBusiness
			}
			ids = append(ids, id)
		}
		switch sourceText(row["status"]) {
		case "preview", "queued", "running", "needs_review":
			s.verifyPins("sync:"+s.id, ids, true)
		}
		m, e = sourceMap(row, "checkpoint")
		if e != nil {
			return e
		}
		if e = s.syncCheckpoint(m); e != nil {
			return e
		}
		if e = s.emit("integration_connection", sourceText(row["connection_id"]), "connection_id"); e != nil {
			return e
		}
		return s.emit("sync_binding_reference", sourceText(row["binding_id"]), "binding_id")
	case "thought_sync_steps":
		_, e := sourceMap(row, "result")
		return e // remote API response; tokens/block IDs are not Assets IDs
	case "project_operation_receipts":
		if sourceText(row["resource_kind"]) != "thought" {
			s.unresolved("foreign_operation_namespace_archived")
			return nil
		}
		m, e := sourceMap(row, "result")
		if e != nil {
			return e
		}
		return s.projectResult(m, sourceText(row["resource_id"]))
	case "thought_reference_mutations":
		m, e := sourceMap(row, "change")
		if e != nil {
			return e
		}
		if _, e = sourceMap(row, "delivered_result"); e != nil {
			return e
		}
		if e = s.referenceChange(m); e != nil {
			return e
		}
		return s.emit("assets_reference_intent", sourceText(row["asset_intent_id"]), "asset_intent_id")
	case "thought_saved_filters":
		_, e := sourceMap(row, "criteria")
		return e
	case "thought_reading_states":
		_, e := sourceMap(row, "position")
		return e
	case "thought_community_favorites": // user-owned bookmark; source resource path never grants community visibility
	case "thought_import_receipts":
		_, e := sourceMap(row, "receipt")
		return e
	default:
		s.unresolved("known_table_unclassified")
	}
	return nil
}
