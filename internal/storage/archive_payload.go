package storage

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
	"github.com/google/uuid"
)

func invalidBackup() error { return fault.New(422, "invalid_backup", "备份内容无效或不完整") }

type archiveObject = map[string]any

func archiveObjectOf(value any) archiveObject { row, _ := value.(map[string]any); return row }
func archiveText(value any) string            { text, _ := value.(string); return text }
func archiveRows(value any) ([]archiveObject, error) {
	if value == nil {
		return []archiveObject{}, nil
	}
	values, ok := value.([]any)
	if !ok || len(values) > 10000 {
		return nil, invalidBackup()
	}
	rows := make([]archiveObject, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		row := archiveObjectOf(value)
		id := archiveText(row["id"])
		if id == "" || seen[id] {
			return nil, invalidBackup()
		}
		seen[id] = true
		rows = append(rows, row)
	}
	return rows, nil
}
func archiveGroup(payload archiveObject, key string) ([]archiveObject, error) {
	value, found := payload[key]
	if found && value == nil {
		return nil, invalidBackup()
	}
	return archiveRows(value)
}
func archiveInteger(value any, fallback int64) (int64, error) {
	if value == nil {
		return fallback, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return 0, invalidBackup()
	}
	var integer jsonio.Integer64
	if integer.UnmarshalJSON(raw) != nil || integer < 0 {
		return 0, invalidBackup()
	}
	return int64(integer), nil
}
func archiveTime(value any) (string, error) {
	text, ok := value.(string)
	if !ok || len(text) > 64 {
		return "", invalidBackup()
	}
	// SQLite/Python datetime output can be naive. It represents UTC in the
	// owning provider and is normalized before JSON-schema format validation.
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999Z07:00:00", "2006-01-02T15:04:05.999999999Z0700", "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999", "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02"} {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed.UTC().Format(time.RFC3339Nano), nil
		}
	}
	return "", invalidBackup()
}
func archiveTimes(row archiveObject, keys ...string) error {
	for _, key := range keys {
		if value, ok := row[key]; ok && value != nil {
			normalized, err := archiveTime(value)
			if err != nil {
				return err
			}
			row[key] = normalized
		}
	}
	return nil
}
func archiveSubset(row archiveObject, keys ...string) archiveObject {
	result := archiveObject{}
	for _, key := range keys {
		if value, found := row[key]; found {
			result[key] = value
		}
	}
	return result
}

// upgradeBackup only adapts the old portable formats, never normal writes or
// the full installation migration. It preserves original notebook/folder IDs
// until the separately journaled import allocates the destination identities.
func upgradeBackup(payload archiveObject, newID func() string) (archiveObject, error) {
	version, err := archiveInteger(payload["version"], 0)
	if err != nil || version < 1 || version > 9 || payload["format"] != "thought-workshop-backup" {
		return nil, invalidBackup()
	}
	if version <= 2 {
		project, home := newID(), newID()
		notes := []any{}
		books, err := archiveRows(payload["notebooks"])
		if err != nil {
			return nil, err
		}
		for i, book := range books {
			notes = append(notes, archiveObject{"id": book["id"], "title": book["title"], "knowledge_base_id": project, "parent_id": nil, "position": i, "is_home": false, "document": document.Empty().Value, "schema_version": 2})
		}
		values, ok := payload["notes"].([]any)
		if payload["notes"] != nil && !ok {
			return nil, invalidBackup()
		}
		if len(values)+len(books)+1 > 10000 {
			return nil, invalidBackup()
		}
		for i, value := range values {
			note := archiveObjectOf(value)
			if note == nil {
				return nil, invalidBackup()
			}
			if _, exists := note["id"]; !exists {
				note["id"] = newID()
			}
			note["knowledge_base_id"] = project
			note["parent_id"] = note["notebook_id"]
			delete(note, "notebook_id")
			note["position"] = i
			note["is_home"] = false
			note["schema_version"] = 2
			notes = append(notes, note)
		}
		notes = append(notes, archiveObject{"id": home, "knowledge_base_id": project, "title": "首页", "is_home": true, "parent_id": nil, "document": document.Empty().Value, "schema_version": 2})
		payload = archiveObject{"format": "thought-workshop-backup", "version": 4, "assets": payload["assets"], "knowledge_bases": []any{archiveObject{"id": project, "title": "导入的知识库", "home_note_id": home}}, "folders": []any{}, "notes": notes}
		version = 4
	}
	folders, err := archiveRows(payload["folders"])
	if err != nil {
		return nil, err
	}
	if value, found := payload["notes"]; found && value == nil && version >= 4 && len(folders) == 0 {
		return nil, invalidBackup()
	}
	notes, err := archiveRows(payload["notes"])
	if err != nil {
		return nil, err
	}
	converted := make([]any, 0, len(folders)+len(notes))
	if len(folders)+len(notes) > 10000 {
		return nil, invalidBackup()
	}
	for _, folder := range folders {
		converted = append(converted, archiveObject{"id": folder["id"], "knowledge_base_id": folder["knowledge_base_id"], "parent_id": folder["parent_id"], "position": folder["position"], "title": folder["title"], "is_home": false, "document": document.Empty().Value, "schema_version": 2, "created_at": folder["created_at"], "updated_at": folder["updated_at"]})
	}
	for _, note := range notes {
		if _, exists := note["parent_id"]; !exists {
			note["parent_id"] = note["folder_id"]
		}
		delete(note, "folder_id")
		converted = append(converted, note)
	}
	if version == 3 || len(folders) > 0 {
		payload["version"] = 4
	}
	payload["folders"] = []any{}
	payload["notes"] = converted
	return payload, nil
}

func parseBackupManifest(raw []byte) (backupPayload, error) {
	return parseBackupManifestIDs(raw, uuid.NewString)
}
func parseBackupManifestIDs(raw []byte, newID func() string) (backupPayload, error) {
	result := backupPayload{Format: "thought-workshop-backup", Version: 9, Knowledge: []KnowledgeBase{}, Notes: []Note{}, Folders: []any{}, History: []HistorySnapshot{}, Templates: []Template{}, Checkpoints: []Checkpoint{}, Multitables: map[string]backupTable{}, Assets: []backupAsset{}}
	if len(raw) > backupManifestLimit {
		return result, fault.New(413, "backup_capacity", "备份清单超过大小限制")
	}
	if !utf8.Valid(raw) {
		return result, invalidBackup()
	}
	var payload archiveObject
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&payload) != nil || payload == nil {
		return result, invalidBackup()
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return result, invalidBackup()
	}
	payload, err := upgradeBackup(payload, newID)
	if err != nil {
		return result, err
	}
	projects, err := archiveGroup(payload, "knowledge_bases")
	if err != nil {
		return result, err
	}
	notes, err := archiveRows(payload["notes"])
	if err != nil {
		return result, err
	}
	assetRows, err := archiveGroup(payload, "assets")
	if err != nil {
		return result, err
	}
	assets := map[string]bool{}
	for _, asset := range assetRows {
		var row backupAsset
		encoded, err := json.Marshal(asset)
		if err != nil || json.Unmarshal(encoded, &row) != nil || row.Path == "" || row.Filename == "" || row.ContentType == "" {
			return result, invalidBackup()
		}
		assets[row.ID] = true
		result.Assets = append(result.Assets, row)
	}
	checkFiles := func(raw json.RawMessage) error {
		doc, err := document.Normalize(raw)
		if err != nil {
			return err
		}
		for _, id := range fileIDs(doc) {
			if !assets[id] {
				return invalidBackup()
			}
		}
		return nil
	}
	projectIndex := map[string]KnowledgeBase{}
	for _, source := range projects {
		if err := archiveTimes(source, "created_at", "updated_at", "deleted_at"); err != nil {
			return result, err
		}
		encoded, _ := json.Marshal(archiveSubset(source, "title", "description", "cover_asset_id"))
		body, err := document.ParseKnowledge(encoded, false)
		if err != nil {
			return result, err
		}
		encoded, _ = json.Marshal(source)
		var row KnowledgeBase
		if json.Unmarshal(encoded, &row) != nil || row.HomeID == "" {
			return result, invalidBackup()
		}
		row.Title = body.Title
		row.Description = body.Description
		row.CoverID = body.CoverID
		if row.CoverID != nil && !assets[*row.CoverID] {
			return result, invalidBackup()
		}
		projectIndex[row.ID] = row
		result.Knowledge = append(result.Knowledge, row)
	}
	noteIndex := map[string]Note{}
	for _, source := range notes {
		if err := archiveTimes(source, "created_at", "updated_at", "deleted_at"); err != nil {
			return result, err
		}
		position, err := archiveInteger(source["position"], 0)
		if err != nil {
			return result, err
		}
		source["position"] = position
		encoded, _ := json.Marshal(archiveSubset(source, "knowledge_base_id", "kind", "title", "parent_id", "document", "schema_version", "tags", "pinned", "favorite"))
		body, err := document.ParseNote("ThoughtNoteIn", encoded)
		if err != nil {
			return result, err
		}
		encoded, _ = json.Marshal(source)
		var row Note
		if json.Unmarshal(encoded, &row) != nil {
			return result, invalidBackup()
		}
		row.Kind = body.Kind
		row.Title = body.Title
		row.ParentID = body.ParentID
		row.KnowledgeID = body.KnowledgeBaseID
		row.SchemaVersion = body.SchemaVersion
		row.Tags = body.Tags
		row.Pinned = body.Pinned
		row.Favorite = body.Favorite
		row.Document, err = body.Document.JSON()
		if err != nil {
			return result, err
		}
		if err := checkFiles(row.Document); err != nil {
			return result, err
		}
		base, exists := projectIndex[row.KnowledgeID]
		if !exists || row.Home != (row.ID == base.HomeID) {
			return result, invalidBackup()
		}
		noteIndex[row.ID] = row
		result.Notes = append(result.Notes, row)
	}
	for _, project := range result.Knowledge {
		home, found := noteIndex[project.HomeID]
		if !found || home.KnowledgeID != project.ID || !home.Home || home.ParentID != nil || home.Deleted != nil || home.Kind != "note" {
			return result, invalidBackup()
		}
	}
	// Mark each ancestry once so a long valid chain does not require quadratic
	// directory walks. A parent may be trashed but must stay inside its library.
	marks := map[string]uint8{}
	for _, note := range result.Notes {
		path := []string{}
		current := note
		for marks[current.ID] != 2 {
			if marks[current.ID] == 1 {
				return result, invalidBackup()
			}
			marks[current.ID] = 1
			path = append(path, current.ID)
			if current.ParentID == nil {
				break
			}
			parent, found := noteIndex[*current.ParentID]
			if !found || parent.Home || parent.KnowledgeID != current.KnowledgeID {
				return result, invalidBackup()
			}
			current = parent
		}
		for _, id := range path {
			marks[id] = 2
		}
	}
	if err := parseBackupHistory(payload, &result, noteIndex, checkFiles); err != nil {
		return result, err
	}
	if err := parseBackupTools(payload, &result, noteIndex, assets, checkFiles); err != nil {
		return result, err
	}
	if err := parseBackupTables(payload, &result, noteIndex, assets); err != nil {
		return result, err
	}
	return result, nil
}

func parseBackupHistory(payload archiveObject, result *backupPayload, notes map[string]Note, checkFiles func(json.RawMessage) error) error {
	values, ok := payload["history"].([]any)
	_, present := payload["history"]
	if present && !ok {
		return invalidBackup()
	}
	ids := map[string]bool{}
	revisions := map[string]map[int64]bool{}
	for _, value := range values {
		row := archiveObjectOf(value)
		if row == nil {
			return invalidBackup()
		}
		if err := archiveTimes(row, "created_at"); err != nil {
			return err
		}
		raw, _ := json.Marshal(row)
		normalized, err := document.NormalizeTransport("ThoughtHistorySnapshot", raw)
		if err != nil {
			return err
		}
		var history HistorySnapshot
		if json.Unmarshal(normalized, &history) != nil || history.ID == "" || notes[history.NoteID].ID == "" || ids[history.ID] {
			return invalidBackup()
		}
		if revisions[history.NoteID] == nil {
			revisions[history.NoteID] = map[int64]bool{}
		}
		if revisions[history.NoteID][history.Revision] {
			return invalidBackup()
		}
		if err := checkFiles(history.Document); err != nil {
			return err
		}
		ids[history.ID] = true
		revisions[history.NoteID][history.Revision] = true
		result.History = append(result.History, history)
	}
	return nil
}

func parseBackupTools(payload archiveObject, result *backupPayload, notes map[string]Note, assets map[string]bool, checkFiles func(json.RawMessage) error) error {
	templates, err := archiveGroup(payload, "templates")
	if err != nil {
		return err
	}
	for _, source := range templates {
		if err := archiveTimes(source, "created_at", "updated_at"); err != nil {
			return err
		}
		raw, _ := json.Marshal(source)
		normalized, err := knowledgetools.NormalizeTransport("TemplateOut", raw)
		if err != nil {
			return err
		}
		var template Template
		if json.Unmarshal(normalized, &template) != nil {
			return invalidBackup()
		}
		bodyRaw, _ := json.Marshal(archiveSubset(source, "name", "description", "document", "kind", "multitable", "schema_version", "tags"))
		body, err := knowledgetools.DecodeTemplate(bodyRaw, false)
		if err != nil {
			return err
		}
		template.Name = body.Name
		template.Tags = body.Tags
		template.Kind = body.Kind
		template.Document = body.Document
		template.Multitable = body.Multitable
		if err := checkFiles(template.Document); err != nil {
			return err
		}
		if template.Multitable != nil {
			for _, id := range template.Multitable.AssetIDs() {
				if !assets[id] {
					return invalidBackup()
				}
			}
		}
		result.Templates = append(result.Templates, template)
	}
	checkpoints, err := archiveGroup(payload, "checkpoints")
	if err != nil {
		return err
	}
	history := map[string]string{}
	for _, row := range result.History {
		history[row.ID] = row.NoteID
	}
	for _, source := range checkpoints {
		if err := archiveTimes(source, "created_at"); err != nil {
			return err
		}
		raw, _ := json.Marshal(source)
		normalized, err := knowledgetools.NormalizeTransport("CheckpointOut", raw)
		if err != nil {
			return err
		}
		var checkpoint Checkpoint
		if json.Unmarshal(normalized, &checkpoint) != nil || notes[checkpoint.Note].ID == "" || history[checkpoint.History] != checkpoint.Note {
			return invalidBackup()
		}
		result.Checkpoints = append(result.Checkpoints, checkpoint)
	}
	return nil
}

func parseBackupTables(payload archiveObject, result *backupPayload, notes map[string]Note, assets map[string]bool) error {
	values := archiveObjectOf(payload["multitables"])
	_, present := payload["multitables"]
	if present && values == nil {
		return invalidBackup()
	}
	expected := 0
	for _, note := range notes {
		if note.Kind == "multitable" {
			expected++
			if _, ok := values[note.ID]; !ok {
				return invalidBackup()
			}
		}
	}
	if len(values) != expected {
		return invalidBackup()
	}
	for id, value := range values {
		if notes[id].Kind != "multitable" {
			return invalidBackup()
		}
		source := archiveObjectOf(value)
		if source == nil {
			return invalidBackup()
		}
		raw, _ := json.Marshal(source["state"])
		state, err := multitable.DecodeSnapshot(raw)
		if err != nil {
			return err
		}
		if err := multitable.Validate(&state); err != nil {
			return err
		}
		revision, err := archiveInteger(source["revision"], -1)
		if err != nil || revision < 0 {
			return invalidBackup()
		}
		table := backupTable{State: state, Revision: revision, History: []backupTableChange{}}
		checkAssets := func(state multitable.Snapshot) error {
			for _, id := range state.AssetIDs() {
				if !assets[id] {
					return invalidBackup()
				}
			}
			return nil
		}
		if err := checkAssets(state); err != nil {
			return err
		}
		rows, ok := source["history"].([]any)
		if !ok || len(rows) == 0 {
			return invalidBackup()
		}
		entities := map[string]json.RawMessage{}
		last := int64(-1)
		for _, value := range rows {
			row := archiveObjectOf(value)
			if row == nil {
				return invalidBackup()
			}
			if err := archiveTimes(row, "created_at"); err != nil {
				return err
			}
			rev, err := archiveInteger(row["revision"], -1)
			if err != nil || rev <= last || rev > revision {
				return invalidBackup()
			}
			last = rev
			raw, _ := json.Marshal(row)
			var change backupTableChange
			if json.Unmarshal(raw, &change) != nil || change.Created == "" {
				return invalidBackup()
			}
			if row["checkpoint"] != nil {
				raw, _ := json.Marshal(row["checkpoint"])
				checkpoint, err := multitable.DecodeSnapshot(raw)
				if err != nil {
					return err
				}
				if err := multitable.Validate(&checkpoint); err != nil {
					return err
				}
				change.Checkpoint = &checkpoint
				entities, err = backupEntities(checkpoint)
				if err != nil {
					return err
				}
			} else {
				for i := range change.Changes {
					c := &change.Changes[i]
					if !strings.HasPrefix(c.Key, "table:") && !strings.HasPrefix(c.Key, "record:") {
						return invalidBackup()
					}
					for _, target := range []*json.RawMessage{&c.Before, &c.After} {
						if len(*target) == 0 || bytes.Equal(bytes.TrimSpace(*target), []byte("null")) {
							*target = json.RawMessage("null")
							continue
						}
						fields := map[string]json.RawMessage{}
						if json.Unmarshal(*target, &fields) != nil {
							return invalidBackup()
						}
						name := "RecordSpec"
						if _, ok := fields["fields"]; ok {
							name = "TableSpec"
						}
						normalized, err := multitable.NormalizeTransport(name, *target)
						if err != nil {
							return err
						}
						*target = normalized
					}
					prior, found := entities[c.Key]
					if (!found && !bytes.Equal(c.Before, []byte("null"))) || (found && !multitable.Equal(prior, c.Before)) {
						return invalidBackup()
					}
					if bytes.Equal(c.After, []byte("null")) {
						delete(entities, c.Key)
					} else {
						entities[c.Key] = c.After
					}
				}
			}
			historical, err := multitable.FromEntities(entities)
			if err != nil {
				return err
			}
			if err := multitable.Validate(&historical); err != nil {
				return err
			}
			if err := checkAssets(historical); err != nil {
				return err
			}
			table.History = append(table.History, change)
		}
		current, err := backupEntities(state)
		if err != nil {
			return err
		}
		if !multitable.Equal(current, entities) {
			return invalidBackup()
		}
		result.Multitables[id] = table
	}
	return nil
}
