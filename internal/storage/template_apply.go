package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
	"github.com/google/uuid"
)

func (s *Store) ApplyTemplate(ctx context.Context, owner, templateID, request string, body knowledgetools.TemplateApply, author Author) (Note, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return Note{}, err
	}
	defer unlock()
	hash, err := fingerprint(map[string]any{"template_id": templateID, "body": body})
	if err != nil {
		return Note{}, err
	}
	noteID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-template-note\x00"+owner+"\x00"+request)).String()
	scope := operations.Scope{Owner: owner, Kind: "thought-template-apply", Resource: noteID, Request: request, Fingerprint: hash}
	if saved, found, err := replay[Note](ctx, s.db, scope); found || err != nil {
		return saved, err
	}
	template, err := getTemplate(ctx, s.db, owner, templateID)
	if err != nil {
		return Note{}, err
	}
	if (template.Kind == "multitable") != (template.Multitable != nil) {
		return Note{}, fault.New(500, "invalid_template", "多维表格模板快照不完整")
	}
	if template.Revision != int64(body.Expected) {
		return Note{}, fault.Revision(int64(body.Expected), template.Revision, template)
	}
	doc, err := document.Normalize(template.Document)
	if err != nil {
		return Note{}, err
	}
	doc, ids, err := s.normalizeFiles(ctx, owner, doc)
	if err != nil {
		return Note{}, err
	}
	var data *multitable.Snapshot
	if template.Multitable != nil {
		mapping := map[string]string{}
		for _, id := range template.Multitable.EntityIDs() {
			mapping[id] = uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-template-entity\x00"+owner+"\x00"+request+"\x00"+id)).String()
		}
		notes, assets := map[string]string{}, map[string]string{}
		for _, id := range template.Multitable.NoteIDs() {
			notes[id] = id
		}
		for _, id := range template.Multitable.AssetIDs() {
			assets[id] = id
			if _, err := s.libraryAsset(ctx, owner, id); err != nil {
				return Note{}, err
			}
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		value, err := template.Multitable.Remap(mapping, notes, assets)
		if err != nil {
			return Note{}, err
		}
		if err := multitable.Validate(&value); err != nil {
			return Note{}, err
		}
		data = &value
	}
	slices.Sort(ids)
	// Normalize the inherited note through its own business contract.
	rawDoc, err := doc.JSON()
	if err != nil {
		return Note{}, err
	}
	raw, err := json.Marshal(map[string]any{"knowledge_base_id": body.Knowledge, "parent_id": body.Parent, "title": body.Title, "kind": template.Kind, "document": json.RawMessage(rawDoc), "tags": template.Tags, "schema_version": 3, "expected_knowledge_revision": int64(body.KnowledgeRevision)})
	if err != nil {
		return Note{}, err
	}
	candidate, err := document.ParseNote("ThoughtNoteCreate", raw)
	if err != nil {
		return Note{}, err
	}
	changes := []referenceOutcome{{Kind: "note", ID: noteID, Expected: -1, Revision: 0, Assets: ids}}
	return perform(ctx, s, scope, changes, func(tx *sql.Tx) (Note, error) {
		current, err := getTemplate(ctx, tx, owner, templateID)
		if err != nil {
			return Note{}, err
		}
		if current.Revision != int64(body.Expected) {
			return Note{}, fault.Revision(int64(body.Expected), current.Revision, current)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE thought_templates SET revision=revision WHERE owner_user_id=? AND id=? AND revision=?", owner, templateID, int64(body.Expected)); err != nil {
			return Note{}, err
		}
		if _, err := reserveKnowledge(ctx, tx, owner, body.Knowledge, int64(body.KnowledgeRevision), false); err != nil {
			return Note{}, err
		}
		if err := parentExists(ctx, tx, owner, body.Knowledge, body.Parent); err != nil {
			return Note{}, err
		}
		if err := validateTargets(ctx, tx, owner, candidate.Document, doc); err != nil {
			return Note{}, err
		}
		var position int64
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(max(position),0)+1 FROM thought_notes WHERE owner_user_id=? AND knowledge_base_id=? AND parent_id IS ? AND is_home=0 AND deleted_at IS NULL", owner, body.Knowledge, body.Parent).Scan(&position); err != nil {
			return Note{}, err
		}
		note, err := insertNote(ctx, tx, owner, noteID, candidate, position)
		if err != nil {
			return Note{}, err
		}
		if data != nil {
			empty := multitable.Snapshot{Tables: []multitable.Table{}, Records: map[string][]multitable.Record{}}
			if err := validateTableEntityIDs(ctx, tx, empty, *data); err != nil {
				return Note{}, err
			}
			if err := persistTableState(ctx, tx, noteID, empty, *data); err != nil {
				return Note{}, err
			}
			if err := journalTables(ctx, tx, noteID, 0, empty, *data, author, true); err != nil {
				return Note{}, err
			}
			note.searchText = tableSearchText(*data)
			note.Excerpt = prefix(note.searchText, 240)
			if _, err := tx.ExecContext(ctx, "UPDATE thought_notes SET search_text=? WHERE id=? AND owner_user_id=?", note.searchText, noteID, owner); err != nil {
				return Note{}, err
			}
		}
		if err := appendHistory(ctx, tx, note, candidate.Document, author, "create"); err != nil {
			return Note{}, err
		}
		return note, nil
	})
}
