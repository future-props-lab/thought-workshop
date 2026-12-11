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

type DuplicateResult struct {
	Root      string   `json:"root_id"`
	Notes     []string `json:"note_ids"`
	Knowledge string   `json:"knowledge_base_id"`
}

func (s *Store) Duplicate(ctx context.Context, owner, id, request string, body knowledgetools.DuplicateInput, author Author) (DuplicateResult, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return DuplicateResult{}, err
	}
	defer unlock()
	hash, err := fingerprint(body)
	if err != nil {
		return DuplicateResult{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-duplicate", Resource: id, Request: request, Fingerprint: hash}
	if saved, found, err := replay[DuplicateResult](ctx, s.db, scope); found || err != nil {
		return saved, err
	}
	source, err := readCopySource(ctx, s.db, owner, id, body.Subtree)
	if err != nil {
		return DuplicateResult{}, err
	}
	snapshot := source.snapshot()
	if source.Knowledge.Revision != int64(body.SourceRevision) || !multitable.Equal(snapshot.Revisions, body.Revisions) {
		return DuplicateResult{}, fault.Revision(int64(body.SourceRevision), source.Knowledge.Revision, snapshot)
	}
	notes, entities := map[string]string{}, map[string]string{}
	tables := map[string]tableCopy{}
	for _, note := range source.Notes {
		notes[note.ID] = uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-copy-note\x00"+owner+"\x00"+request+"\x00"+note.ID)).String()
		if note.Kind == "multitable" {
			value, err := readTableCopy(ctx, s.db, note)
			if err != nil {
				return DuplicateResult{}, err
			}
			tables[note.ID] = value
			for _, id := range value.IDs {
				entities[id] = uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-copy-entity\x00"+owner+"\x00"+request+"\x00"+id)).String()
			}
		}
	}
	type candidate struct {
		source Note
		body   document.NoteInput
		refs   []string
		table  *tableCopy
		state  *multitable.Snapshot
	}
	candidates := []candidate{}
	changes := []referenceOutcome{}
	for _, note := range source.Notes {
		doc, err := document.Normalize(note.Document)
		if err != nil {
			return DuplicateResult{}, err
		}
		doc, err = doc.RemapReferences(notes, entities)
		if err != nil {
			return DuplicateResult{}, err
		}
		doc, refs, err := s.normalizeFiles(ctx, owner, doc)
		if err != nil {
			return DuplicateResult{}, err
		}
		title := note.Title
		parent := body.Parent
		if note.ID == id {
			title = prefix(title, 230) + "（副本）"
		} else {
			if note.ParentID == nil {
				return DuplicateResult{}, fault.New(422, "invalid_tree", "子文档缺少父节点")
			}
			mapped, found := notes[*note.ParentID]
			if !found {
				return DuplicateResult{}, fault.New(422, "invalid_tree", "复制范围缺少父节点")
			}
			parent = &mapped
		}
		rawDoc, err := doc.JSON()
		if err != nil {
			return DuplicateResult{}, err
		}
		raw, err := json.Marshal(map[string]any{"knowledge_base_id": body.Knowledge, "parent_id": parent, "title": title, "kind": note.Kind, "document": json.RawMessage(rawDoc), "tags": note.Tags, "schema_version": 3})
		if err != nil {
			return DuplicateResult{}, err
		}
		input, err := document.ParseNote("ThoughtNoteIn", raw)
		if err != nil {
			return DuplicateResult{}, err
		}
		item := candidate{source: note, body: input, refs: refs}
		revision := int64(0)
		if table, ok := tables[note.ID]; ok {
			assets, targets := map[string]string{}, map[string]string{}
			for _, asset := range table.Assets {
				if _, err := s.libraryAsset(ctx, owner, asset); err != nil {
					return DuplicateResult{}, err
				}
				assets[asset] = asset
				if !slices.Contains(item.refs, asset) {
					item.refs = append(item.refs, asset)
				}
			}
			for _, target := range table.Notes {
				targets[target] = target
			}
			for old, mapped := range notes {
				targets[old] = mapped
			}
			state, err := table.State.Remap(entities, targets, assets)
			if err != nil {
				return DuplicateResult{}, err
			}
			if err := multitable.Validate(&state); err != nil {
				return DuplicateResult{}, err
			}
			item.state = &state
			history := make([]tableCopyHistory, 0, len(table.History))
			for _, row := range table.History {
				row.State, err = row.State.Remap(entities, targets, assets)
				if err != nil {
					return DuplicateResult{}, err
				}
				if err := multitable.Validate(&row.State); err != nil {
					return DuplicateResult{}, err
				}
				history = append(history, row)
			}
			table.State = state
			table.History = history
			item.table = &table
			revision = note.Revision
		}
		slices.Sort(item.refs)
		changes = append(changes, referenceOutcome{Kind: "note", ID: notes[note.ID], Expected: -1, Revision: revision, Assets: item.refs})
		candidates = append(candidates, item)
	}
	return perform(ctx, s, scope, changes, func(tx *sql.Tx) (DuplicateResult, error) {
		// Re-read the complete source set inside the transaction after asset
		// preparation; a changed tree or any changed document rejects the copy.
		current, err := readCopySource(ctx, tx, owner, id, body.Subtree)
		if err != nil {
			return DuplicateResult{}, err
		}
		if !multitable.Equal(snapshot, current.snapshot()) {
			return DuplicateResult{}, fault.Revision(int64(body.SourceRevision), current.Knowledge.Revision, current.snapshot())
		}
		if _, err := reserveKnowledge(ctx, tx, owner, body.Knowledge, int64(body.KnowledgeRevision), false); err != nil {
			return DuplicateResult{}, err
		}
		if err := parentExists(ctx, tx, owner, body.Knowledge, body.Parent); err != nil {
			return DuplicateResult{}, err
		}
		var position int64
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(max(position),-1)+1 FROM thought_notes WHERE owner_user_id=? AND knowledge_base_id=? AND parent_id IS ? AND is_home=0 AND deleted_at IS NULL", owner, body.Knowledge, body.Parent).Scan(&position); err != nil {
			return DuplicateResult{}, err
		}
		result := DuplicateResult{Root: notes[id], Knowledge: body.Knowledge, Notes: []string{}}
		for _, item := range candidates {
			at := item.source.Position
			if item.source.ID == id {
				at = position
			}
			created, err := insertNote(ctx, tx, owner, notes[item.source.ID], item.body, at)
			if err != nil {
				return result, err
			}
			if err := appendHistory(ctx, tx, created, item.body.Document, author, "create"); err != nil {
				return result, err
			}
			result.Notes = append(result.Notes, created.ID)
		}
		for _, item := range candidates {
			if item.table == nil {
				continue
			}
			noteID := notes[item.source.ID]
			empty := multitable.Snapshot{Tables: []multitable.Table{}, Records: map[string][]multitable.Record{}}
			if err := validateTableEntityIDs(ctx, tx, empty, *item.state); err != nil {
				return result, err
			}
			if err := validateTableTargets(ctx, tx, owner, tables[item.source.ID].State.NoteIDs(), item.state.NoteIDs()); err != nil {
				return result, err
			}
			if err := persistTableState(ctx, tx, noteID, empty, *item.state); err != nil {
				return result, err
			}
			previous := empty
			for _, row := range item.table.History {
				a := Author{}
				if row.Author != nil {
					a.ID = *row.Author
				}
				if err := journalTables(ctx, tx, noteID, row.Revision, previous, row.State, a, row.Checkpoint); err != nil {
					return result, err
				}
				if _, err := tx.ExecContext(ctx, "UPDATE thought_data_changes SET created_at=? WHERE note_id=? AND revision=?", row.Created, noteID, row.Revision); err != nil {
					return result, err
				}
				previous = row.State
			}
			if _, err := tx.ExecContext(ctx, "UPDATE thought_notes SET revision=?,search_text=? WHERE id=? AND owner_user_id=?", item.source.Revision, tableSearchText(*item.state), noteID, owner); err != nil {
				return result, err
			}
		}
		// Embedded views can target another copied document, so validate only
		// after every table and view is present in this same transaction.
		for _, item := range candidates {
			prior, err := document.Normalize(item.source.Document)
			if err != nil {
				return result, err
			}
			if err := validateTargets(ctx, tx, owner, item.body.Document, prior); err != nil {
				return result, err
			}
		}
		return result, nil
	})
}
