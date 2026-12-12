package storage

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
)

func fileIDs(doc document.Document) []string {
	images, attachments := doc.Files()
	result := slices.Clone(images)
	for _, id := range attachments {
		if !slices.Contains(result, id) {
			result = append(result, id)
		}
	}
	slices.Sort(result)
	if result == nil {
		result = []string{}
	}
	return result
}
func (s *Store) libraryAsset(ctx context.Context, owner, id string) (assets.Asset, error) {
	if s.Assets == nil {
		return assets.Asset{}, fault.New(503, "asset_metadata_unavailable", "素材目录尚未连接")
	}
	row, err := s.Assets.Describe(ctx, owner, id)
	if err != nil {
		return row, err
	}
	if row.ProjectID.Valid || row.GalgameProjectID.Valid || row.VideoProjectID.Valid || row.MotionProjectID.Valid {
		return row, fault.New(404, "not_found", "素材不属于当前文件库")
	}
	return row, nil
}
func (s *Store) cover(ctx context.Context, owner string, id *string) ([]string, error) {
	if id == nil {
		return []string{}, nil
	}
	row, err := s.libraryAsset(ctx, owner, *id)
	if err != nil {
		return nil, err
	}
	if row.Kind != "image" {
		return nil, fault.New(404, "not_found", "封面图片不存在")
	}
	return []string{*id}, nil
}
func (s *Store) normalizeFiles(ctx context.Context, owner string, doc document.Document) (document.Document, []string, error) {
	raw, err := doc.JSON()
	if err != nil {
		return doc, nil, err
	}
	doc, err = document.Normalize(raw)
	if err != nil {
		return doc, nil, err
	}
	images, attachments := doc.Files()
	ids := fileIDs(doc)
	rows := map[string]assets.Asset{}
	for _, id := range ids {
		row, err := s.libraryAsset(ctx, owner, id)
		if err != nil {
			return doc, nil, err
		}
		rows[id] = row
	}
	for _, id := range images {
		if rows[id].Kind != "image" {
			return doc, nil, fault.New(422, "thought_error", "图片引用必须为图片文件")
		}
	}
	extensions := []string{".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".txt", ".md", ".csv", ".json", ".zip"}
	for _, id := range attachments {
		if !slices.Contains(extensions, strings.ToLower(filepath.Ext(rows[id].OriginalFilename))) {
			return doc, nil, fault.New(422, "thought_error", "不支持此附件类型")
		}
	}
	var visit func(document.Object)
	visit = func(node document.Object) {
		if node["type"] == "attachment" {
			attributes, _ := node["attrs"].(map[string]any)
			id, _ := attributes["assetId"].(string)
			row := rows[id]
			node["attrs"] = document.Object{"assetId": id, "filename": row.OriginalFilename, "mimeType": row.MIMEType, "byteSize": row.ByteSize}
		}
		children, _ := node["content"].([]any)
		for _, child := range children {
			node, _ := child.(map[string]any)
			visit(node)
		}
	}
	visit(doc.Value)
	raw, err = doc.JSON()
	if err != nil {
		return doc, nil, err
	}
	doc, err = document.Normalize(raw)
	return doc, ids, err
}
func (s *Store) notePins(ctx context.Context, owner, id string, prospective []string) ([]string, error) {
	_, current, err := loadNote(ctx, s.db, owner, id)
	if err != nil {
		return nil, err
	}
	found := map[string]bool{}
	for _, id := range append(fileIDs(current), prospective...) {
		found[id] = true
	}
	rows, err := s.db.QueryContext(ctx, "SELECT a.asset_id FROM thought_history_assets a JOIN thought_note_history h ON h.id=a.history_id WHERE h.note_id=? UNION SELECT asset_id FROM thought_data_assets WHERE note_id=? UNION SELECT asset_id FROM thought_note_assets WHERE note_id=?", id, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		found[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	result := make([]string, 0, len(found))
	for id := range found {
		result = append(result, id)
	}
	slices.Sort(result)
	return result, nil
}
func references(doc document.Document) ([]string, [][3]string) {
	ids := map[string]bool{}
	views := [][3]string{}
	var visit func(document.Object)
	visit = func(node document.Object) {
		kind, _ := node["type"].(string)
		attributes, _ := node["attrs"].(map[string]any)
		referenceKind, found := attributes["kind"]
		if !found {
			referenceKind = "note"
		}
		if slices.Contains([]string{"documentReference", "documentCard", "documentDirectory", "multitableView"}, kind) {
			if referenceKind == "note" {
				key := "noteId"
				if kind == "documentDirectory" {
					key = "parentId"
				}
				if id, ok := attributes[key].(string); ok && id != "" {
					ids[id] = true
				}
			}
			if kind == "multitableView" {
				var target [3]string
				target[0], _ = attributes["noteId"].(string)
				target[1], _ = attributes["tableId"].(string)
				target[2], _ = attributes["viewId"].(string)
				if target[0] != "" {
					views = append(views, target)
				}
			}
		}
		children, _ := node["content"].([]any)
		for _, child := range children {
			value, _ := child.(map[string]any)
			visit(value)
		}
	}
	visit(doc.Value)
	result := make([]string, 0, len(ids))
	for id := range ids {
		result = append(result, id)
	}
	slices.Sort(result)
	return result, views
}
func validateTargets(ctx context.Context, q query, owner string, doc, prior document.Document) error {
	ids, views := references(doc)
	old, oldViews := references(prior)
	for _, view := range views {
		if slices.Contains(oldViews, view) {
			continue
		}
		var count int
		if err := q.QueryRowContext(ctx, "SELECT count(*) FROM thought_data_views v JOIN thought_data_tables t ON t.id=v.table_id JOIN thought_notes n ON n.id=t.note_id WHERE n.owner_user_id=? AND n.id=? AND n.kind='multitable' AND n.deleted_at IS NULL AND t.id=? AND v.id=?", owner, view[0], view[1], view[2]).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			return fault.New(404, "not_found", "多维表格视图不存在或不可访问")
		}
	}
	for _, id := range ids {
		if slices.Contains(old, id) {
			continue
		}
		var count int
		if err := q.QueryRowContext(ctx, "SELECT count(*) FROM thought_notes n JOIN thought_knowledge_bases k ON k.id=n.knowledge_base_id WHERE n.owner_user_id=? AND k.owner_user_id=? AND n.id=? AND n.deleted_at IS NULL AND k.deleted_at IS NULL", owner, owner, id).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			return fault.New(404, "not_found", "引用文档不存在或不可访问")
		}
	}
	return nil
}
func indexReferences(ctx context.Context, tx *sql.Tx, note string, doc document.Document) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM thought_document_references WHERE note_id=?", note); err != nil {
		return err
	}
	ids, _ := references(doc)
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, "INSERT INTO thought_document_references(note_id,target_id) VALUES(?,?)", note, id); err != nil {
			return err
		}
	}
	return nil
}
func indexAssets(ctx context.Context, tx *sql.Tx, note string, doc document.Document) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM thought_note_assets WHERE note_id=?", note); err != nil {
		return err
	}
	for _, id := range fileIDs(doc) {
		if err := operations.RequireProjectInsert(tx.ExecContext(ctx, "INSERT INTO thought_note_assets(note_id,asset_id) VALUES(?,?)", note, id)); err != nil {
			return err
		}
	}
	return nil
}
