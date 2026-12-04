package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/google/uuid"
)

// Initial table persistence is part of the same new-note transaction. Subsequent
// multitable changes use the dedicated typed editing and journal protocol.
func initializeMultitable(ctx context.Context, tx *sql.Tx, note Note) error {
	tableID, viewID := uuid.NewString(), uuid.NewString()
	fields := []map[string]any{}
	names := []string{"名称", "状态", "截止日期", "备注"}
	types := []string{"text", "single", "date", "text"}
	for i, name := range names {
		id := uuid.NewString()
		options := []map[string]any{}
		if types[i] == "single" {
			for _, label := range []string{"待开始", "进行中", "已完成"} {
				options = append(options, map[string]any{"id": uuid.NewString(), "label": label, "color": "#7c89c9"})
			}
		}
		fields = append(fields, map[string]any{"id": id, "name": name, "type": types[i], "position": i, "options": options, "config": map[string]any{}})
	}
	config := map[string]any{"filters": []any{}, "filter_mode": "all", "sorts": []any{}, "group_field_id": nil, "column_order": []string{}, "hidden_fields": []string{}, "column_widths": map[string]int{}, "stack_field_id": nil, "date_field_id": nil, "color_rules": []any{}}
	view := map[string]any{"id": viewID, "name": "表格", "type": "grid", "position": 0, "config": config}
	table := map[string]any{"id": tableID, "name": "数据表 1", "position": 0, "fields": fields, "views": []any{view}, "groups": []any{}}
	if _, err := tx.ExecContext(ctx, "INSERT INTO thought_data_tables(id,note_id,name,position,groups) VALUES(?,?,?,0,'[]')", tableID, note.ID, "数据表 1"); err != nil {
		return err
	}
	for _, field := range fields {
		options, err := json.Marshal(field["options"])
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO thought_data_fields(id,table_id,name,type,position,options,config) VALUES(?,?,?,?,?,?,'{}')", field["id"], tableID, field["name"], field["type"], field["position"], string(options)); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(config)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO thought_data_views(id,table_id,name,type,position,config) VALUES(?,?,'表格','grid',0,?)", viewID, tableID, string(raw)); err != nil {
		return err
	}
	checkpoint, err := json.Marshal(map[string]any{"tables": []any{table}, "records": map[string]any{tableID: []any{}}})
	if err != nil {
		return err
	}
	changes, err := json.Marshal([]any{map[string]any{"key": "table:" + tableID, "before": nil, "after": table}})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO thought_data_changes(id,note_id,revision,changes,checkpoint,author_id,created_at) VALUES(?,?,?,?,?,NULL,?)", uuid.NewString(), note.ID, note.Revision, string(changes), string(checkpoint), now())
	return err
}
