package storage

import (
	"bytes"
	"container/heap"
	"context"
	"database/sql"
	"encoding/json"

	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

type archiveOrder []int

func (q archiveOrder) Len() int           { return len(q) }
func (q archiveOrder) Less(i, j int) bool { return q[i] < q[j] }
func (q archiveOrder) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *archiveOrder) Push(value any)    { *q = append(*q, value.(int)) }
func (q *archiveOrder) Pop() any          { value := (*q)[len(*q)-1]; *q = (*q)[:len(*q)-1]; return value }

func orderedArchiveNotes(notes []Note) ([]Note, error) {
	indexes := map[string]int{}
	children := map[string][]int{}
	ready := &archiveOrder{}
	for i, note := range notes {
		if _, exists := indexes[note.ID]; exists {
			return nil, invalidBackup()
		}
		indexes[note.ID] = i
	}
	for i, note := range notes {
		if note.ParentID == nil {
			heap.Push(ready, i)
		} else {
			if _, exists := indexes[*note.ParentID]; !exists {
				return nil, invalidBackup()
			}
			children[*note.ParentID] = append(children[*note.ParentID], i)
		}
	}
	result := make([]Note, 0, len(notes))
	for ready.Len() > 0 {
		note := notes[heap.Pop(ready).(int)]
		result = append(result, note)
		for _, i := range children[note.ID] {
			heap.Push(ready, i)
		}
	}
	if len(result) != len(notes) {
		return nil, invalidBackup()
	}
	return result, nil
}

// persistThoughtImport contains only local business SQL. The caller either
// rolls the entire transaction back as a preflight, or publishes it alongside
// the terminal source receipt after the sealed files have settled.
func persistThoughtImport(ctx context.Context, tx *sql.Tx, owner string, plan thoughtImportPlan) error {
	if plan.Protocol != 2 {
		return invalidBackup()
	}
	if plan.Into != "" {
		if plan.Expected == nil {
			return invalidBackup()
		}
		if _, err := reserveKnowledge(ctx, tx, owner, plan.Into, *plan.Expected, false); err != nil {
			return err
		}
	}
	for _, row := range plan.Payload.Knowledge {
		if _, err := tx.ExecContext(ctx, "INSERT INTO thought_knowledge_bases(id,owner_user_id,title,description,cover_asset_id,home_note_id,revision,deleted_at,created_at,updated_at) VALUES(?,?,?,?,?,?,0,?,?,?)", row.ID, owner, row.Title, row.Description, row.CoverID, row.HomeID, row.Deleted, row.CreatedAt, row.UpdatedAt); err != nil {
			return err
		}
	}
	notes, err := orderedArchiveNotes(plan.Payload.Notes)
	if err != nil {
		return err
	}
	historyRevisions := map[string]int64{}
	for _, history := range plan.Payload.History {
		if history.Revision >= historyRevisions[history.NoteID] {
			historyRevisions[history.NoteID] = history.Revision + 1
		}
	}
	for _, row := range notes {
		doc, err := document.Normalize(row.Document)
		if err != nil {
			return err
		}
		tags, err := json.Marshal(row.Tags)
		if err != nil {
			return err
		}
		// A multitable's data revision can precede its latest rich-text history
		// revision. The import snapshot follows the history, and the table's own
		// current revision is restored after its complete journal is inserted.
		revision := historyRevisions[row.ID]
		search := doc.Text()
		if data, exists := plan.Payload.Multitables[row.ID]; exists {
			search = tableSearchText(data.State)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO thought_notes(id,owner_user_id,knowledge_base_id,parent_id,position,is_home,title,kind,document,schema_version,search_text,tags,pinned,favorite,revision,deleted_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,3,?,?,?,?,?,?,?,?)", row.ID, owner, row.KnowledgeID, row.ParentID, row.Position, row.Home, row.Title, row.Kind, string(row.Document), search, string(tags), row.Pinned, row.Favorite, revision, row.Deleted, row.CreatedAt, row.UpdatedAt); err != nil {
			return err
		}
		if err := indexAssets(ctx, tx, row.ID, doc); err != nil {
			return err
		}
		if err := indexReferences(ctx, tx, row.ID, doc); err != nil {
			return err
		}
	}
	for _, row := range plan.Payload.History {
		tags, err := json.Marshal(row.Tags)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO thought_note_history(id,note_id,revision,title,document,schema_version,tags,author_id,author_name,source,created_at) VALUES(?,?,?,?,?,?,?,NULL,?,?,?)", row.ID, row.NoteID, row.Revision, row.Title, string(row.Document), row.SchemaVersion, string(tags), row.AuthorName, row.Source, row.CreatedAt); err != nil {
			return err
		}
		doc, err := document.Normalize(row.Document)
		if err != nil {
			return err
		}
		for _, id := range fileIDs(doc) {
			if _, err := tx.ExecContext(ctx, "INSERT INTO thought_history_assets(history_id,asset_id) VALUES(?,?)", row.ID, id); err != nil {
				return err
			}
		}
	}
	for _, row := range notes {
		// Use the raw owner-bound row because a legitimately trashed source
		// knowledge base is inaccessible through normal private-read APIs.
		current, doc, err := scanNote(tx.QueryRowContext(ctx, "SELECT "+noteColumns+" FROM thought_notes n WHERE n.owner_user_id=? AND n.id=?", owner, row.ID))
		if err != nil {
			return err
		}
		if err := appendHistory(ctx, tx, current, doc, plan.Author, "import"); err != nil {
			return err
		}
	}
	for _, row := range plan.Payload.Templates {
		tags, err := json.Marshal(row.Tags)
		if err != nil {
			return err
		}
		var table any
		if row.Multitable != nil {
			raw, err := json.Marshal(row.Multitable)
			if err != nil {
				return err
			}
			table = string(raw)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO thought_templates(id,owner_user_id,name,description,document,kind,multitable,schema_version,tags,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,3,?,0,?,?)", row.ID, owner, row.Name, row.Description, string(row.Document), row.Kind, table, string(tags), row.Created, row.Updated); err != nil {
			return err
		}
		doc, err := document.Normalize(row.Document)
		if err != nil {
			return err
		}
		ids := fileIDs(doc)
		if row.Multitable != nil {
			ids = append(ids, row.Multitable.AssetIDs()...)
		}
		seen := map[string]bool{}
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			if _, err := tx.ExecContext(ctx, "INSERT INTO thought_template_assets(template_id,asset_id) VALUES(?,?)", row.ID, id); err != nil {
				return err
			}
		}
	}
	for _, row := range plan.Payload.Checkpoints {
		if _, err := tx.ExecContext(ctx, "INSERT INTO thought_checkpoints(id,note_id,history_id,name,revision,created_at) VALUES(?,?,?,?,0,?)", row.ID, row.Note, row.History, row.Name, row.Created); err != nil {
			return err
		}
	}
	for id, data := range plan.Payload.Multitables {
		empty := multitable.Snapshot{Tables: []multitable.Table{}, Records: map[string][]multitable.Record{}}
		if err := validateTableEntityIDs(ctx, tx, empty, data.State); err != nil {
			return err
		}
		if err := persistTableState(ctx, tx, id, empty, data.State); err != nil {
			return err
		}
		previous := empty
		entities := map[string]json.RawMessage{}
		for _, row := range data.History {
			if row.Checkpoint != nil {
				entities, err = multitable.Entities(*row.Checkpoint)
				if err != nil {
					return err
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
			current, err := multitable.FromEntities(entities)
			if err != nil {
				return err
			}
			author := Author{}
			if row.Author != nil {
				author.ID = *row.Author
			}
			if err := journalTables(ctx, tx, id, row.Revision, previous, current, author, row.Checkpoint != nil); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE thought_data_changes SET created_at=? WHERE note_id=? AND revision=?", row.Created, id, row.Revision); err != nil {
				return err
			}
			previous = current
		}
		if _, err := tx.ExecContext(ctx, "UPDATE thought_notes SET revision=? WHERE id=? AND owner_user_id=?", data.Revision, id, owner); err != nil {
			return err
		}
	}
	return nil
}
