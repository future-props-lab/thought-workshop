package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
	"github.com/google/uuid"
)

type tableEntities map[string]map[string]string

func entityOwners(state multitable.Snapshot) tableEntities {
	result := tableEntities{}
	for _, name := range []string{"thought_data_tables", "thought_data_fields", "thought_data_views", "thought_data_records"} {
		result[name] = map[string]string{}
	}
	for _, t := range state.Tables {
		result["thought_data_tables"][t.ID] = ""
		for _, f := range t.Fields {
			result["thought_data_fields"][f.ID] = t.ID
		}
		for _, v := range t.Views {
			result["thought_data_views"][v.ID] = t.ID
		}
		for _, r := range state.Records[t.ID] {
			result["thought_data_records"][r.ID] = t.ID
		}
	}
	return result
}
func validateTableEntities(ctx context.Context, q query, owner string, before, after multitable.Snapshot) error {
	if err := validateTableEntityIDs(ctx, q, before, after); err != nil {
		return err
	}
	return validateTableTargets(ctx, q, owner, before.NoteIDs(), after.NoteIDs())
}
func validateTableEntityIDs(ctx context.Context, q query, before, after multitable.Snapshot) error {
	old, current := entityOwners(before), entityOwners(after)
	for _, name := range []string{"thought_data_tables", "thought_data_fields", "thought_data_views", "thought_data_records"} {
		for id, table := range current[name] {
			if previous, found := old[name][id]; found {
				if previous != table {
					return fault.New(422, "invalid_id", "不能跨表移动字段、视图或记录")
				}
				continue
			}
			var exists int
			if err := q.QueryRowContext(ctx, "SELECT count(*) FROM "+name+" WHERE id=?", id).Scan(&exists); err != nil {
				return err
			}
			if exists != 0 {
				return fault.New(422, "invalid_id", "实体 ID 已被使用")
			}
		}
	}
	return nil
}
func validateTableTargets(ctx context.Context, q query, owner string, prior, targets []string) error {
	for _, id := range targets {
		if slices.Contains(prior, id) {
			continue
		}
		var exists int
		if err := q.QueryRowContext(ctx, "SELECT count(*) FROM thought_notes WHERE id=? AND owner_user_id=? AND deleted_at IS NULL", id, owner).Scan(&exists); err != nil {
			return err
		}
		if exists != 1 {
			return fault.New(404, "not_found", "引用文档不存在或不可访问")
		}
	}
	return nil
}
func persistTableState(ctx context.Context, tx *sql.Tx, note string, before, after multitable.Snapshot) error {
	for _, table := range before.Tables {
		if _, found := after.Table(table.ID); !found {
			if _, err := tx.ExecContext(ctx, "DELETE FROM thought_data_tables WHERE id=? AND note_id=?", table.ID, note); err != nil {
				return err
			}
		}
	}
	for _, table := range after.Tables {
		previous, found := before.Table(table.ID)
		if !found || !multitable.Equal(previous, table) {
			groups, err := json.Marshal(table.Groups)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO thought_data_tables(id,note_id,name,position,groups) VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,position=excluded.position,groups=excluded.groups`, table.ID, note, table.Name, int64(table.Position), string(groups)); err != nil {
				return err
			}
			for _, name := range []string{"thought_data_fields", "thought_data_views"} {
				if _, err := tx.ExecContext(ctx, "DELETE FROM "+name+" WHERE table_id=?", table.ID); err != nil {
					return err
				}
			}
			for _, field := range table.Fields {
				options, err := json.Marshal(field.Options)
				if err != nil {
					return err
				}
				config, err := json.Marshal(field.Config)
				if err != nil {
					return err
				}
				if err := operations.RequireProjectInsert(tx.ExecContext(ctx, "INSERT INTO thought_data_fields(id,table_id,name,type,position,options,config) VALUES(?,?,?,?,?,?,?)", field.ID, table.ID, field.Name, field.Type, int64(field.Position), string(options), string(config))); err != nil {
					return err
				}
			}
			for _, view := range table.Views {
				config, err := json.Marshal(view.Config)
				if err != nil {
					return err
				}
				if err := operations.RequireProjectInsert(tx.ExecContext(ctx, "INSERT INTO thought_data_views(id,table_id,name,type,position,config) VALUES(?,?,?,?,?,?)", view.ID, table.ID, view.Name, view.Type, int64(view.Position), string(config))); err != nil {
					return err
				}
			}
		}
		old, rows := map[string]multitable.Record{}, map[string]multitable.Record{}
		for _, r := range before.Records[table.ID] {
			old[r.ID] = r
		}
		for _, r := range after.Records[table.ID] {
			rows[r.ID] = r
		}
		for id := range old {
			if _, found := rows[id]; !found {
				if _, err := tx.ExecContext(ctx, "DELETE FROM thought_data_records WHERE id=? AND table_id=?", id, table.ID); err != nil {
					return err
				}
			}
		}
		for _, r := range after.Records[table.ID] {
			if previous, found := old[r.ID]; found && multitable.Equal(previous, r) {
				continue
			}
			values, err := json.Marshal(r.Values)
			if err != nil {
				return err
			}
			if err := operations.RequireProjectInsert(tx.ExecContext(ctx, `INSERT INTO thought_data_records(id,table_id,position,"values") VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET position=excluded.position,"values"=excluded."values"`, r.ID, table.ID, int64(r.Position), string(values))); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM thought_document_references WHERE note_id=?", note); err != nil {
		return err
	}
	for _, id := range after.NoteIDs() {
		if _, err := tx.ExecContext(ctx, "INSERT INTO thought_document_references(note_id,target_id) VALUES(?,?)", note, id); err != nil {
			return err
		}
	}
	return nil
}
func journalTables(ctx context.Context, tx *sql.Tx, note string, revision int64, before, after multitable.Snapshot, author Author, checkpoint bool) error {
	changes, err := multitable.Changes(before, after)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	var count int64
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM thought_data_changes WHERE note_id=?", note).Scan(&count); err != nil {
		return err
	}
	var anchor any
	if checkpoint || count%100 == 0 {
		value, err := json.Marshal(after)
		if err != nil {
			return err
		}
		anchor = string(value)
	}
	var authorID any
	if author.ID != "" {
		authorID = author.ID
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO thought_data_changes(id,note_id,revision,changes,checkpoint,author_id,created_at) VALUES(?,?,?,?,?,?,?)", uuid.NewString(), note, revision, string(raw), anchor, authorID, now()); err != nil {
		return err
	}
	for _, id := range after.AssetIDs() {
		if err := retainTableAsset(ctx, tx, note, id); err != nil {
			return err
		}
	}
	return nil
}

// Revisions may share an attachment. An ignored insert is safe only when
// this particular note already retains this particular asset.
func retainTableAsset(ctx context.Context, tx *sql.Tx, note, asset string) error {
	result, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO thought_data_assets(note_id,asset_id) VALUES(?,?)", note, asset)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 1 {
		return err
	}
	if count == 0 {
		var linked bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM thought_data_assets WHERE note_id=? AND asset_id=?)", note, asset).Scan(&linked); err != nil {
			return err
		}
		if linked {
			return nil
		}
	}
	return fault.New(503, "thought_retention_unavailable", "未能确认多维表历史素材关联")
}

func tableSearchText(state multitable.Snapshot) string {
	values := []string{}
	for _, table := range state.Tables {
		values = append(values, table.Name)
	}
	// JSON object insertion order has no semantic meaning; use a stable field
	// order for generated search projections without changing stored cell values.
	for _, table := range state.Tables {
		for _, record := range state.Records[table.ID] {
			for _, field := range table.Fields {
				if value, ok := record.Values[field.ID]; ok && value != nil {
					values = append(values, multitable.PythonString(value))
				}
			}
		}
	}
	return prefix(strings.Join(values, "\n"), 2*1024*1024)
}
func tableConflict(ctx context.Context, q query, note Note, expected int64) error {
	state, err := tableSnapshot(ctx, q, note.ID)
	if err != nil {
		return err
	}
	return fault.Revision(expected, note.Revision, multitable.BatchOut{Structure: structure(note, state), Records: state.Records})
}
func (s *Store) ApplyTables(ctx context.Context, owner, noteID, request string, batch multitable.Batch, author Author, lookup Members) (multitable.BatchOut, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return multitable.BatchOut{}, err
	}
	defer unlock()
	hash, err := fingerprint(batch)
	if err != nil {
		return multitable.BatchOut{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-table-edit", Resource: noteID, Request: request, Fingerprint: hash}
	if saved, found, err := replay[multitable.BatchOut](ctx, s.db, scope); found || err != nil {
		return saved, err
	}
	note, err := tableNote(ctx, s.db, owner, noteID)
	if err != nil {
		return multitable.BatchOut{}, err
	}
	if note.Revision != int64(batch.Expected) {
		return multitable.BatchOut{}, tableConflict(ctx, s.db, note, int64(batch.Expected))
	}
	before, err := tableSnapshot(ctx, s.db, noteID)
	if err != nil {
		return multitable.BatchOut{}, err
	}
	applied, err := before.Apply(batch, multitable.ApplyOptions{})
	if err != nil {
		return multitable.BatchOut{}, err
	}
	return s.commitTables(ctx, scope, note, before, applied.State, applied.Changed, author, lookup, false)
}
func (s *Store) commitTables(ctx context.Context, scope operations.Scope, note Note, before, after multitable.Snapshot, changed map[string][]multitable.Record, author Author, lookup Members, checkpoint bool) (multitable.BatchOut, error) {
	return s.commitTablesGuarded(ctx, scope, note, before, after, changed, author, lookup, checkpoint, nil)
}

type tableWriteGuard func(context.Context, tableQuery, Note, multitable.Snapshot, multitable.Snapshot) error

func (s *Store) commitTablesGuarded(ctx context.Context, scope operations.Scope, note Note, before, after multitable.Snapshot, changed map[string][]multitable.Record, author Author, lookup Members, checkpoint bool, guard tableWriteGuard) (multitable.BatchOut, error) {
	result := multitable.BatchOut{}
	if guard != nil {
		if err := guard(ctx, s.db, note, before, after); err != nil {
			return result, err
		}
	}
	if err := multitable.Validate(&after); err != nil {
		return result, err
	}
	introduced := []string{}
	prior := before.PeopleIDs()
	for _, id := range after.PeopleIDs() {
		if !slices.Contains(prior, id) {
			introduced = append(introduced, id)
		}
	}
	active, err := members(ctx, lookup, introduced)
	if err != nil {
		return result, err
	}
	for _, id := range introduced {
		if _, ok := active[id]; !ok {
			return result, fault.New(422, "invalid_member", "只能选择当前账号的成员")
		}
	}
	for _, id := range after.AssetIDs() {
		if _, err := s.libraryAsset(ctx, scope.Owner, id); err != nil {
			return result, err
		}
	}
	if err := validateTableEntities(ctx, s.db, scope.Owner, before, after); err != nil {
		return result, err
	}
	pins, err := s.notePins(ctx, scope.Owner, note.ID, after.AssetIDs())
	if err != nil {
		return result, err
	}
	changes := []referenceOutcome{{Kind: "note", ID: note.ID, Expected: note.Revision, Revision: note.Revision + 1, Assets: pins}}
	return perform(ctx, s, scope, changes, func(tx *sql.Tx) (multitable.BatchOut, error) {
		fresh, err := tableNote(ctx, tx, scope.Owner, note.ID)
		if err != nil {
			return result, err
		}
		if guard != nil {
			if err := guard(ctx, tx, fresh, before, after); err != nil {
				return result, err
			}
		}
		if fresh.Revision != note.Revision {
			return result, tableConflict(ctx, tx, fresh, note.Revision)
		}
		if err := validateTableEntities(ctx, tx, scope.Owner, before, after); err != nil {
			return result, err
		}
		update, err := tx.ExecContext(ctx, "UPDATE thought_notes SET revision=revision+1,updated_at=?,search_text=? WHERE id=? AND owner_user_id=? AND revision=? AND deleted_at IS NULL", now(), tableSearchText(after), note.ID, scope.Owner, note.Revision)
		if err != nil {
			return result, err
		}
		count, err := update.RowsAffected()
		if err != nil {
			return result, err
		}
		if count != 1 {
			return result, fault.New(409, "revision_conflict", "表格已被修改")
		}
		if err := persistTableState(ctx, tx, note.ID, before, after); err != nil {
			return result, err
		}
		if err := journalTables(ctx, tx, note.ID, note.Revision+1, before, after, author, checkpoint); err != nil {
			return result, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE thought_knowledge_bases SET updated_at=? WHERE id=? AND owner_user_id=?", now(), note.KnowledgeID, scope.Owner); err != nil {
			return result, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE thought_publications SET updated_at=? WHERE active=1 AND EXISTS(SELECT 1 FROM thought_published_articles a WHERE a.publication_id=thought_publications.id AND a.note_id=? AND a.active=1)", now(), note.ID); err != nil {
			return result, err
		}
		saved, err := tableSnapshot(ctx, tx, note.ID)
		if err != nil {
			return result, err
		}
		fresh.Revision++
		if changed == nil {
			changed = map[string][]multitable.Record{}
		}
		return multitable.BatchOut{Structure: structure(fresh, saved), Records: changed}, nil
	})
}
