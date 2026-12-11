package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
	"github.com/google/uuid"
)

type ImportResult struct {
	Warnings  []string `json:"warnings"`
	Notes     []string `json:"note_ids"`
	Knowledge []string `json:"knowledge_base_ids"`
}
type thoughtImportPlan struct {
	Protocol int                           `json:"go_protocol"`
	Payload  backupPayload                 `json:"payload"`
	Output   ImportResult                  `json:"output"`
	Scope    operations.Scope              `json:"scope"`
	Into     string                        `json:"into_knowledge_base_id"`
	Expected *int64                        `json:"expected_revision"`
	Author   Author                        `json:"author"`
	Manifest assets.ThoughtArchiveManifest `json:"manifest"`
}

func normalizeArchiveMetadata(doc document.Document, metadata map[string]assets.Asset) (document.Document, error) {
	images, _ := doc.Files()
	for _, id := range images {
		if metadata[id].ID == "" || metadata[id].Kind != "image" {
			return doc, fault.New(422, "invalid_archive_image", "备份图片原件无效")
		}
	}
	var visit func(document.Object) error
	visit = func(node document.Object) error {
		if node["type"] == "attachment" {
			attrs, _ := node["attrs"].(map[string]any)
			id, _ := attrs["assetId"].(string)
			row := metadata[id]
			if row.ID == "" {
				return invalidBackup()
			}
			if !slices.Contains([]string{".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".txt", ".md", ".csv", ".json", ".zip"}, strings.ToLower(filepath.Ext(row.OriginalFilename))) {
				return invalidBackup()
			}
			node["attrs"] = document.Object{"assetId": row.ID, "filename": row.OriginalFilename, "mimeType": row.MIMEType, "byteSize": row.ByteSize}
		}
		children, _ := node["content"].([]any)
		for _, child := range children {
			if value, ok := child.(map[string]any); ok {
				if err := visit(value); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := visit(doc.Value); err != nil {
		return doc, err
	}
	raw, err := doc.JSON()
	if err != nil {
		return doc, err
	}
	return document.Normalize(raw)
}

func archiveEntityIDs(data backupTable) ([]string, error) {
	ids := data.State.EntityIDs()
	for _, row := range data.History {
		if row.Checkpoint != nil {
			ids = append(ids, row.Checkpoint.EntityIDs()...)
		}
		for _, change := range row.Changes {
			for _, raw := range []json.RawMessage{change.Before, change.After} {
				if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
					continue
				}
				var fields map[string]json.RawMessage
				if json.Unmarshal(raw, &fields) != nil {
					return nil, invalidBackup()
				}
				if _, ok := fields["fields"]; ok {
					table, err := multitable.DecodeTable(raw)
					if err != nil {
						return nil, err
					}
					ids = append(ids, (multitable.Snapshot{Tables: []multitable.Table{table}}).EntityIDs()...)
				} else {
					var record struct {
						ID string `json:"id"`
					}
					if json.Unmarshal(raw, &record) != nil || record.ID == "" {
						return nil, invalidBackup()
					}
					ids = append(ids, record.ID)
				}
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func remapArchiveTable(data backupTable, entities, notes, files map[string]string) (backupTable, error) {
	result := backupTable{Revision: data.Revision, History: []backupTableChange{}}
	state, err := data.State.Remap(entities, notes, files)
	if err != nil {
		return result, err
	}
	if err := multitable.Validate(&state); err != nil {
		return result, err
	}
	result.State = state
	sourceEntities := map[string]json.RawMessage{}
	previous := multitable.Snapshot{Tables: []multitable.Table{}, Records: map[string][]multitable.Record{}}
	for _, row := range data.History {
		if row.Checkpoint != nil {
			sourceEntities, err = multitable.Entities(*row.Checkpoint)
			if err != nil {
				return result, err
			}
		} else {
			for _, change := range row.Changes {
				if len(change.After) == 0 || bytes.Equal(bytes.TrimSpace(change.After), []byte("null")) {
					delete(sourceEntities, change.Key)
				} else {
					sourceEntities[change.Key] = change.After
				}
			}
		}
		original, err := multitable.FromEntities(sourceEntities)
		if err != nil {
			return result, err
		}
		current, err := original.Remap(entities, notes, files)
		if err != nil {
			return result, err
		}
		if err := multitable.Validate(&current); err != nil {
			return result, err
		}
		out := backupTableChange{Revision: row.Revision, Author: row.Author, Created: row.Created}
		out.Changes, err = multitable.Changes(previous, current)
		if err != nil {
			return result, err
		}
		if row.Checkpoint != nil {
			copy := current
			out.Checkpoint = &copy
		}
		result.History = append(result.History, out)
		previous = current
	}
	if !multitable.Equal(previous, result.State) {
		return result, invalidBackup()
	}
	return result, nil
}

func (s *Store) buildThoughtImportPlan(ctx context.Context, owner string, key assets.ArchiveKey, payload backupPayload, files map[string]string, metadata map[string]assets.Asset, manifestFiles []assets.ArchiveFileKey, scope operations.Scope, into string, expected *int64, author Author) (thoughtImportPlan, error) {
	plan := thoughtImportPlan{Protocol: 2, Payload: backupPayload{Format: payload.Format, Version: 9, Knowledge: []KnowledgeBase{}, Notes: []Note{}, History: []HistorySnapshot{}, Templates: []Template{}, Checkpoints: []Checkpoint{}, Folders: []any{}, Assets: []backupAsset{}, Multitables: map[string]backupTable{}}, Output: ImportResult{Warnings: []string{}, Notes: []string{}, Knowledge: []string{}}, Scope: scope, Into: into, Expected: expected, Author: author, Manifest: assets.ThoughtArchiveManifest{Files: manifestFiles, Projections: []assets.ThoughtArchiveProjection{}}}
	namespace, err := uuid.Parse(key.BatchID)
	if err != nil {
		return plan, invalidBackup()
	}
	allocate := func(group, id string) string { return uuid.NewSHA1(namespace, []byte(group+":"+id)).String() }
	projects, notes, entities, histories, templates := map[string]string{}, map[string]string{}, map[string]string{}, map[string]string{}, map[string]string{}
	for _, row := range payload.Notes {
		notes[row.ID] = allocate("notes", row.ID)
	}
	var target KnowledgeBase
	if into != "" {
		if expected == nil || *expected < 0 {
			return plan, fault.New(422, "validation_error", "导入当前知识库需要修订号")
		}
		target, err = loadKnowledge(ctx, s.db, owner, into, false)
		if err != nil {
			return plan, err
		}
		if target.Revision != *expected {
			return plan, fault.Revision(*expected, target.Revision, target)
		}
		for _, row := range payload.Notes {
			if row.Home {
				notes[row.ID] = target.HomeID
			}
		}
	}
	for _, row := range payload.Knowledge {
		if into != "" {
			projects[row.ID] = into
		} else {
			projects[row.ID] = allocate("knowledge_bases", row.ID)
		}
	}
	for _, row := range payload.Templates {
		templates[row.ID] = allocate("templates", row.ID)
		if row.Multitable != nil {
			for _, id := range row.Multitable.EntityIDs() {
				entities[id] = allocate("entities", id)
			}
		}
	}
	for _, data := range payload.Multitables {
		ids, err := archiveEntityIDs(data)
		if err != nil {
			return plan, err
		}
		for _, id := range ids {
			entities[id] = allocate("entities", id)
		}
	}
	warnings := map[string]bool{}
	remapDoc := func(raw json.RawMessage) (json.RawMessage, error) {
		doc, err := document.Normalize(raw)
		if err != nil {
			return nil, err
		}
		doc, labels, err := doc.RemapImport(notes, entities, files)
		if err != nil {
			return nil, err
		}
		for _, label := range labels {
			warnings[label] = true
		}
		doc, err = normalizeArchiveMetadata(doc, metadata)
		if err != nil {
			return nil, err
		}
		return doc.JSON()
	}
	stamp := timestamp(now())
	for _, source := range payload.Knowledge {
		id := projects[source.ID]
		if !slices.Contains(plan.Output.Knowledge, id) {
			plan.Output.Knowledge = append(plan.Output.Knowledge, id)
		}
		if into != "" {
			continue
		}
		row := source
		row.ID = id
		row.HomeID = notes[source.HomeID]
		row.Revision = 0
		row.Count = 0
		row.Preview = nil
		if source.CoverID != nil {
			mapped, ok := files[*source.CoverID]
			if !ok || metadata[mapped].Kind != "image" {
				return plan, invalidBackup()
			}
			row.CoverID = &mapped
		}
		if row.CreatedAt == "" {
			row.CreatedAt = stamp
		}
		if row.UpdatedAt == "" {
			row.UpdatedAt = stamp
		}
		plan.Payload.Knowledge = append(plan.Payload.Knowledge, row)
	}
	inserted := map[string]bool{}
	for _, source := range payload.Notes {
		if into != "" && source.Home {
			continue
		}
		row := source
		row.ID = notes[source.ID]
		row.KnowledgeID = projects[source.KnowledgeID]
		row.Revision = 0
		row.SchemaVersion = 3
		if source.ParentID != nil {
			mapped := notes[*source.ParentID]
			if mapped == "" {
				return plan, invalidBackup()
			}
			row.ParentID = &mapped
		}
		row.Document, err = remapDoc(source.Document)
		if err != nil {
			return plan, err
		}
		if row.CreatedAt == "" {
			row.CreatedAt = stamp
		}
		if row.UpdatedAt == "" {
			row.UpdatedAt = stamp
		}
		inserted[source.ID] = true
		plan.Payload.Notes = append(plan.Payload.Notes, row)
	}
	plan.Payload.Notes, err = orderedArchiveNotes(plan.Payload.Notes)
	if err != nil {
		return plan, err
	}
	for _, source := range payload.History {
		if !inserted[source.NoteID] {
			continue
		}
		row := source
		row.ID = allocate("history", source.ID)
		row.NoteID = notes[source.NoteID]
		row.AuthorID = nil
		row.Document, err = remapDoc(source.Document)
		if err != nil {
			return plan, err
		}
		histories[source.ID] = row.ID
		plan.Payload.History = append(plan.Payload.History, row)
	}
	for _, source := range payload.Templates {
		row := source
		row.ID = templates[source.ID]
		row.Revision = 0
		row.Schema = 3
		row.Created = stamp
		row.Updated = stamp
		row.Document, err = remapDoc(source.Document)
		if err != nil {
			return plan, err
		}
		if source.Multitable != nil {
			state, err := source.Multitable.Remap(entities, notes, files)
			if err != nil {
				return plan, err
			}
			if err := multitable.Validate(&state); err != nil {
				return plan, err
			}
			row.Multitable = &state
		}
		plan.Payload.Templates = append(plan.Payload.Templates, row)
	}
	for _, source := range payload.Checkpoints {
		if histories[source.History] == "" {
			continue
		}
		row := source
		row.ID = allocate("checkpoints", source.ID)
		row.Note = notes[source.Note]
		row.History = histories[source.History]
		row.Revision = 0
		row.Created = stamp
		plan.Payload.Checkpoints = append(plan.Payload.Checkpoints, row)
	}
	for source, data := range payload.Multitables {
		mapped, err := remapArchiveTable(data, entities, notes, files)
		if err != nil {
			return plan, err
		}
		plan.Payload.Multitables[notes[source]] = mapped
	}
	revisionsByNote := map[string]int64{}
	for _, history := range plan.Payload.History {
		if history.Revision >= revisionsByNote[history.NoteID] {
			if history.Revision == int64(^uint64(0)>>1) {
				return plan, invalidBackup()
			}
			revisionsByNote[history.NoteID] = history.Revision + 1
		}
	}
	for i := range plan.Payload.Notes {
		row := &plan.Payload.Notes[i]
		row.Revision = revisionsByNote[row.ID]
		if row.Revision < 0 {
			return plan, invalidBackup()
		}
		if table, found := plan.Payload.Multitables[row.ID]; found {
			row.Revision = table.Revision
		}
		if !row.Home {
			plan.Output.Notes = append(plan.Output.Notes, row.ID)
		}
	}
	// Every new resource gets its complete initial reference projection. File
	// metadata stays private until this exact manifest is sealed and settled.
	pins := map[string]map[string]bool{}
	revisions := map[string]int64{}
	add := func(kind, id string, revision int64, ids []string) error {
		key := kind + "\x00" + id
		if pins[key] == nil {
			pins[key] = map[string]bool{}
		}
		revisions[key] = revision
		for _, id := range ids {
			if metadata[id].ID == "" {
				return invalidBackup()
			}
			pins[key][id] = true
		}
		return nil
	}
	for _, row := range plan.Payload.Knowledge {
		ids := []string{}
		if row.CoverID != nil {
			ids = append(ids, *row.CoverID)
		}
		if err := add("knowledge-base", row.ID, 0, ids); err != nil {
			return plan, err
		}
	}
	for _, row := range plan.Payload.Notes {
		doc, err := document.Normalize(row.Document)
		if err != nil {
			return plan, err
		}
		if err := add("note", row.ID, row.Revision, fileIDs(doc)); err != nil {
			return plan, err
		}
	}
	for _, row := range plan.Payload.History {
		doc, err := document.Normalize(row.Document)
		if err != nil {
			return plan, err
		}
		key := "note\x00" + row.NoteID
		if err := add("note", row.NoteID, revisions[key], fileIDs(doc)); err != nil {
			return plan, err
		}
	}
	for id, data := range plan.Payload.Multitables {
		if err := add("note", id, data.Revision, data.State.AssetIDs()); err != nil {
			return plan, err
		}
		entities := map[string]json.RawMessage{}
		for _, row := range data.History {
			if row.Checkpoint != nil {
				entities, err = multitable.Entities(*row.Checkpoint)
				if err != nil {
					return plan, err
				}
			} else {
				for _, change := range row.Changes {
					if len(change.After) == 0 || bytes.Equal(bytes.TrimSpace(change.After), []byte("null")) {
						delete(entities, change.Key)
					} else {
						entities[change.Key] = change.After
					}
				}
			}
			state, err := multitable.FromEntities(entities)
			if err != nil {
				return plan, err
			}
			if err := add("note", id, data.Revision, state.AssetIDs()); err != nil {
				return plan, err
			}
		}
	}
	for _, row := range plan.Payload.Templates {
		doc, err := document.Normalize(row.Document)
		if err != nil {
			return plan, err
		}
		ids := fileIDs(doc)
		if row.Multitable != nil {
			ids = append(ids, row.Multitable.AssetIDs()...)
		}
		if err := add("template", row.ID, 0, ids); err != nil {
			return plan, err
		}
	}
	keys := make([]string, 0, len(pins))
	for key := range pins {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		kind, id, _ := strings.Cut(key, "\x00")
		ids := make([]string, 0, len(pins[key]))
		for id := range pins[key] {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		plan.Manifest.Projections = append(plan.Manifest.Projections, assets.ThoughtArchiveProjection{Kind: kind, ID: id, Revision: revisions[key], Assets: ids})
	}
	for label := range warnings {
		plan.Output.Warnings = append(plan.Output.Warnings, label)
	}
	slices.Sort(plan.Output.Warnings)
	if _, err := plan.Manifest.Fingerprint(); err != nil {
		return plan, err
	}
	return plan, nil
}
