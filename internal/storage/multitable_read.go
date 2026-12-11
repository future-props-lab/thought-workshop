package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

type tableQuery interface {
	query
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func tableNote(ctx context.Context, q query, owner, id string) (Note, error) {
	note, _, err := loadNote(ctx, q, owner, id)
	if err != nil {
		return note, err
	}
	if note.Kind != "multitable" || note.Deleted != nil {
		return note, fault.New(404, "not_found", "多维表格不存在")
	}
	return note, nil
}

// A single statement sees one snapshot, including ordered child entities. It
// does not rewrite or semantically upgrade historical rows during a read.
func tableSnapshot(ctx context.Context, q query, id string) (multitable.Snapshot, error) {
	const stmt = `SELECT json_object('tables',json(COALESCE((
 SELECT json_group_array(json(spec)) FROM (
  SELECT json_object('id',t.id,'name',t.name,'position',t.position,'groups',json(COALESCE(t.groups,'[]')),
  'fields',json(COALESCE((SELECT json_group_array(json(item)) FROM (
   SELECT json_object('id',f.id,'name',f.name,'type',f.type,'position',f.position,'options',json(f.options),'config',json(f.config)) AS item FROM thought_data_fields f WHERE f.table_id=t.id ORDER BY f.position,f.id)), '[]')),
  'views',json(COALESCE((SELECT json_group_array(json(item)) FROM (
   SELECT json_object('id',v.id,'name',v.name,'type',v.type,'position',v.position,'config',json(v.config)) AS item FROM thought_data_views v WHERE v.table_id=t.id ORDER BY v.position,v.id)), '[]'))) AS spec
  FROM thought_data_tables t WHERE t.note_id=?1 ORDER BY t.position,t.id)), '[]')),
 'records',json(COALESCE((SELECT json_group_object(id,json(records)) FROM (
  SELECT t.id,COALESCE((SELECT json_group_array(json(item)) FROM (
   SELECT json_object('id',r.id,'position',r.position,'values',json(r."values")) AS item FROM thought_data_records r WHERE r.table_id=t.id ORDER BY r.position,r.id)), '[]') AS records
  FROM thought_data_tables t WHERE t.note_id=?1)), '{}')))`
	var raw string
	if err := q.QueryRowContext(ctx, stmt, id).Scan(&raw); err != nil {
		return multitable.Snapshot{}, err
	}
	return multitable.DecodeSnapshot([]byte(raw))
}
func structure(note Note, state multitable.Snapshot) multitable.Structure {
	return multitable.Structure{NoteID: note.ID, Revision: note.Revision, Tables: state.Tables, Role: "edit", CanEdit: true, CanManage: false}
}
func (s *Store) TableStructure(ctx context.Context, owner, id string) (multitable.Structure, error) {
	note, err := tableNote(ctx, s.db, owner, id)
	if err != nil {
		return multitable.Structure{}, err
	}
	state, err := tableSnapshot(ctx, s.db, id)
	return structure(note, state), err
}
func (s *Store) TableSnapshot(ctx context.Context, owner, id string) (multitable.Snapshot, error) {
	if _, err := tableNote(ctx, s.db, owner, id); err != nil {
		return multitable.Snapshot{}, err
	}
	return tableSnapshot(ctx, s.db, id)
}

// Members resolves only introduced or visible person IDs through the public
// Core directory. The HTTP layer binds it to the authenticated canonical user.
type Members func(context.Context, []string) (map[string]string, error)

func members(ctx context.Context, lookup Members, ids []string) (map[string]string, error) {
	if len(ids) == 0 {
		return map[string]string{}, nil
	}
	if lookup == nil {
		return nil, fault.New(503, "account_directory_unavailable", "账号目录尚未连接")
	}
	return lookup(ctx, ids)
}
func (s *Store) TableRecords(ctx context.Context, owner, noteID, tableID string, query multitable.Query, lookup Members) (multitable.RecordPage, error) {
	result := multitable.RecordPage{Items: []multitable.Record{}, Groups: map[string]int64{}, People: map[string]string{}}
	if query.Offset < 0 || query.Limit < 1 || query.Limit > 200 {
		return result, fault.New(422, "validation_error", "分页范围无效")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	note, err := tableNote(ctx, tx, owner, noteID)
	if err != nil {
		return result, err
	}
	state, err := tableSnapshot(ctx, tx, noteID)
	if err != nil {
		return result, err
	}
	table, ok := state.Table(tableID)
	if !ok {
		return result, fault.New(404, "not_found", "数据表不存在")
	}
	result, err = queryTableRecords(ctx, tx, table, query, note.Revision)
	if err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	visible := multitable.Snapshot{Tables: []multitable.Table{table}, Records: map[string][]multitable.Record{table.ID: result.Items}}
	visible.Tables[0].Fields = slices.Clone(table.Fields)
	// Directory labels concern page records, never hidden field defaults.
	for i := range visible.Tables[0].Fields {
		visible.Tables[0].Fields[i].Config.Defaults = nil
	}
	result.People, err = members(ctx, lookup, visible.PeopleIDs())
	return result, err
}
func queryTableRecords(ctx context.Context, q tableQuery, table multitable.Table, query multitable.Query, revision int64) (multitable.RecordPage, error) {
	result := multitable.RecordPage{Items: []multitable.Record{}, Groups: map[string]int64{}, People: map[string]string{}}
	if query.Offset < 0 || query.Limit < 1 || query.Limit > 200 {
		return result, fault.New(422, "validation_error", "分页范围无效")
	}
	compiled, err := multitable.CompileQuery(table, query)
	if err != nil {
		return result, err
	}
	result.Revision = revision
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM thought_data_records WHERE `+compiled.Where, compiled.Args...).Scan(&result.Total); err != nil {
		return result, err
	}
	rows, err := q.QueryContext(ctx, `SELECT id,position,"values" FROM thought_data_records WHERE `+compiled.Where+` ORDER BY `+compiled.Order+` LIMIT `+strconv.FormatInt(int64(query.Limit), 10)+` OFFSET `+strconv.FormatInt(int64(query.Offset), 10), compiled.Args...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var record multitable.Record
		var raw string
		if err := rows.Scan(&record.ID, &record.Position, &raw); err != nil {
			rows.Close()
			return result, err
		}
		record.Values, err = decodeValues(raw)
		if err != nil {
			rows.Close()
			return result, err
		}
		result.Items = append(result.Items, record)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	if compiled.Group != "" {
		rows, err := q.QueryContext(ctx, `SELECT `+compiled.Group+`,count(*) FROM thought_data_records WHERE `+compiled.Where+` GROUP BY `+compiled.Group, compiled.Args...)
		if err != nil {
			return result, err
		}
		for rows.Next() {
			var value any
			var count int64
			if err := rows.Scan(&value, &count); err != nil {
				rows.Close()
				return result, err
			}
			key := ""
			switch v := value.(type) {
			case string:
				key = v
			case int64:
				key = strconv.FormatInt(v, 10)
			case float64:
				key = strconv.FormatFloat(v, 'f', -1, 64)
			case nil:
			default:
				rows.Close()
				return result, fault.New(500, "invalid_group", "表格分组数据无效")
			}
			result.Groups[key] = count
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return result, err
		}
	}

	return result, nil
}
func decodeValues(raw string) (map[string]any, error) {
	var result map[string]any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	err := decoder.Decode(&result)
	return result, err
}
