package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"github.com/future-props-lab/thought-workshop/internal/document"
)

func literal(value string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(textutil.Trim(value)) + "%"
}

type NoteList struct {
	Items []NoteSummary `json:"items"`
	Total int64         `json:"total"`
	Tags  []string      `json:"tags"`
}
type NoteQuery struct {
	KnowledgeID, Query, ParentID, Tag, View, Sort string
	Offset, Limit                                 int
}

func (s *Store) Notes(ctx context.Context, owner string, input NoteQuery) (NoteList, error) {
	result := NoteList{Items: []NoteSummary{}, Tags: []string{}}
	if input.Offset < 0 || input.Limit < 1 || input.Limit > 100 || utf8.RuneCountInString(input.Query) > 240 || !slices.Contains([]string{"", "all", "recent", "favorites", "pinned", "trash"}, input.View) || !slices.Contains([]string{"", "updated", "title"}, input.Sort) {
		return result, fault.New(422, "validation_error", "笔记查询参数无效")
	}
	if _, err := loadKnowledge(ctx, s.db, owner, input.KnowledgeID, false); err != nil {
		return result, err
	}
	filter := "n.owner_user_id=? AND n.knowledge_base_id=? AND n.is_home=0"
	args := []any{owner, input.KnowledgeID}
	if input.View == "trash" {
		filter += " AND n.deleted_at IS NOT NULL"
	} else {
		filter += " AND n.deleted_at IS NULL"
	}
	if input.ParentID != "" {
		if input.ParentID == "unfiled" {
			filter += " AND n.parent_id IS NULL"
		} else {
			filter += " AND n.parent_id=?"
			args = append(args, input.ParentID)
		}
	}
	if input.View == "favorites" {
		filter += " AND n.favorite=1"
	}
	if input.View == "pinned" {
		filter += " AND n.pinned=1"
	}
	if textutil.Trim(input.Query) != "" {
		filter += ` AND (n.title LIKE ? ESCAPE '\' OR n.search_text LIKE ? ESCAPE '\' OR CAST(n.tags AS TEXT) LIKE ? ESCAPE '\')`
		for range 3 {
			args = append(args, literal(input.Query))
		}
	}
	if input.Tag != "" {
		filter += " AND EXISTS(SELECT 1 FROM json_each(n.tags) WHERE value=?)"
		args = append(args, input.Tag)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM thought_notes n WHERE "+filter, args...).Scan(&result.Total); err != nil {
		return result, err
	}
	order := "n.updated_at DESC"
	if input.Sort == "title" {
		order = "n.title ASC"
	}
	pageArgs := append(slices.Clone(args), input.Limit, input.Offset)
	rows, err := s.db.QueryContext(ctx, "SELECT "+noteColumns+" FROM thought_notes n WHERE "+filter+" ORDER BY n.pinned DESC,"+order+",n.id LIMIT ? OFFSET ?", pageArgs...)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		note, _, err := scanNote(rows)
		if err != nil {
			rows.Close()
			return result, err
		}
		result.Items = append(result.Items, note.NoteSummary)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	rows, err = s.db.QueryContext(ctx, "SELECT DISTINCT value FROM thought_notes n,json_each(n.tags) WHERE n.owner_user_id=? AND n.knowledge_base_id=? AND n.deleted_at IS NULL ORDER BY value", owner, input.KnowledgeID)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return result, err
		}
		result.Tags = append(result.Tags, tag)
	}
	return result, rows.Err()
}
func (s *Store) KnowledgeBases(ctx context.Context, owner, term string, trash bool) ([]KnowledgeBase, error) {
	result := []KnowledgeBase{}
	if utf8.RuneCountInString(term) > 240 {
		return result, fault.New(422, "validation_error", "知识库查询参数无效")
	}
	filter := "deleted_at IS NULL"
	if trash {
		filter = "deleted_at IS NOT NULL"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM thought_knowledge_bases WHERE owner_user_id=? AND `+filter+` AND title LIKE ? ESCAPE '\' ORDER BY updated_at DESC,id`, owner, literal(term))
	if err != nil {
		return result, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return result, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	for _, id := range ids {
		row, err := loadKnowledge(ctx, s.db, owner, id, true)
		if err != nil {
			return result, err
		}
		preview, err := s.preview(ctx, owner, id)
		if err != nil {
			return result, err
		}
		row.Preview = preview
		result = append(result, row)
	}
	return result, nil
}
func (s *Store) preview(ctx context.Context, owner, knowledge string) (any, error) {
	return knowledgePreview(ctx, s.db, owner, knowledge)
}
func knowledgePreview(ctx context.Context, q tableQuery, owner, knowledge string) (any, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+noteColumns+" FROM thought_notes n WHERE n.owner_user_id=? AND n.knowledge_base_id=? AND n.deleted_at IS NULL ORDER BY n.updated_at DESC,n.id LIMIT 1", owner, knowledge)
	if err != nil {
		return nil, err
	}
	if !rows.Next() {
		err := rows.Err()
		rows.Close()
		return nil, err
	}
	note, doc, err := scanNote(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}
	urls := []string{}
	var visit func(document.Object)
	visit = func(node document.Object) {
		if len(urls) >= 4 {
			return
		}
		if node["type"] == "image" {
			attrs, _ := node["attrs"].(map[string]any)
			id, _ := attrs["assetId"].(string)
			if id != "" {
				urls = append(urls, "/v1/files/"+url.PathEscape(id)+"/thumbnail?size=640")
			}
		}
		children, _ := node["content"].([]any)
		for _, child := range children {
			value, _ := child.(map[string]any)
			visit(value)
		}
	}
	visit(doc.Value)
	label, content := prefix(note.Title, 160), prefix(note.searchText, 400)
	hashRaw, err := jsonio.PythonJSONASCII([]any{note.Revision, note.Title, urls, content})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(hashRaw)
	kind := "text"
	if len(urls) > 0 {
		kind = "image"
	}
	return map[string]any{"kind": kind, "source_revision": nil, "source_id": nil, "source_time": 0, "version": hex.EncodeToString(sum[:])[:24], "urls": urls, "label": label, "text": content, "peaks": []float64{}, "cells": []any{}}, nil
}

type Directory struct {
	Knowledge KnowledgeBase `json:"knowledge_base"`
	Documents []NoteSummary `json:"documents"`
}

func (s *Store) Directory(ctx context.Context, owner, id string) (Directory, error) {
	return directory(ctx, s.db, owner, id)
}
func directory(ctx context.Context, q tableQuery, owner, id string) (Directory, error) {
	result := Directory{Documents: []NoteSummary{}}
	knowledge, err := loadKnowledge(ctx, q, owner, id, false)
	if err != nil {
		return result, err
	}
	result.Knowledge = knowledge
	rows, err := q.QueryContext(ctx, "SELECT "+noteColumns+" FROM thought_notes n WHERE n.owner_user_id=? AND n.knowledge_base_id=? AND n.deleted_at IS NULL AND n.is_home=0 ORDER BY n.position,n.id", owner, id)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		note, _, err := scanNote(rows)
		if err != nil {
			return result, err
		}
		result.Documents = append(result.Documents, note.NoteSummary)
	}
	return result, rows.Err()
}
