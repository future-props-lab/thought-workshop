package storage

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
)

type ReferenceTarget struct {
	ID        string  `json:"id"`
	Available bool    `json:"available"`
	Title     string  `json:"title"`
	Knowledge *string `json:"knowledge_base_id"`
	Excerpt   string  `json:"excerpt"`
	Revision  *int64  `json:"revision"`
}

func (s *Store) ResolveReferences(ctx context.Context, owner string, ids []string) ([]ReferenceTarget, error) {
	result := []ReferenceTarget{}
	if len(ids) > 100 {
		return result, fault.New(422, "validation_error", "引用查询过多")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		row := ReferenceTarget{ID: id}
		var knowledge string
		var revision int64
		var search string
		err := s.db.QueryRowContext(ctx, "SELECT n.title,n.knowledge_base_id,n.search_text,n.revision FROM thought_notes n JOIN thought_knowledge_bases k ON k.id=n.knowledge_base_id WHERE n.id=? AND n.owner_user_id=? AND k.owner_user_id=? AND n.deleted_at IS NULL AND k.deleted_at IS NULL", id, owner, owner).Scan(&row.Title, &knowledge, &search, &revision)
		if err != nil && err != sql.ErrNoRows {
			return result, err
		}
		if err == nil {
			row.Available = true
			row.Knowledge = &knowledge
			row.Revision = &revision
			row.Excerpt = prefix(search, 240)
		}
		result = append(result, row)
	}
	return result, nil
}
func (s *Store) Backlinks(ctx context.Context, owner, noteID string, offset, limit int) ([]NoteSummary, error) {
	result := []NoteSummary{}
	if offset < 0 || limit < 1 || limit > 100 {
		return result, fault.New(422, "validation_error", "分页参数无效")
	}
	targets, err := s.ResolveReferences(ctx, owner, []string{noteID})
	if err != nil {
		return result, err
	}
	if !targets[0].Available {
		return result, fault.New(404, "not_found", "文档不存在")
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+noteColumns+" FROM thought_notes n JOIN thought_document_references ref ON ref.note_id=n.id JOIN thought_knowledge_bases k ON k.id=n.knowledge_base_id WHERE ref.target_id=? AND n.owner_user_id=? AND k.owner_user_id=? AND n.deleted_at IS NULL AND k.deleted_at IS NULL ORDER BY n.updated_at DESC,n.id LIMIT ? OFFSET ?", noteID, owner, owner, limit, offset)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		row, _, err := scanNote(rows)
		if err != nil {
			return result, err
		}
		result = append(result, row.NoteSummary)
	}
	return result, rows.Err()
}

type SearchHit struct {
	NoteSummary
	KnowledgeTitle string   `json:"knowledge_base_title"`
	Path           []string `json:"path"`
	Snippet        string   `json:"snippet"`
}
type SearchResult struct {
	Items []SearchHit `json:"items"`
	Total int64       `json:"total"`
}

func searchLike(value string) string {
	return "%" + strings.NewReplacer("/", "//", "%", "/%", "_", "/_").Replace(value) + "%"
}
func snippet(text, query string) string {
	start := 0
	if query != "" {
		index := strings.Index(textutil.Lower(text), textutil.Lower(query))
		if index >= 0 {
			start = max(0, utf8.RuneCountInString(textutil.Lower(text)[:index])-60)
		}
	}
	runes := []rune(text)
	start = min(start, len(runes))
	result := string(runes[start:min(start+240, len(runes))])
	if start > 0 {
		result = "…" + result
	}
	if len(runes) > start+240 {
		result += "…"
	}
	return result
}
func (s *Store) Search(ctx context.Context, owner string, criteria knowledgetools.Criteria, offset, limit int) (SearchResult, error) {
	result := SearchResult{Items: []SearchHit{}}
	if offset < 0 || limit < 1 || limit > 100 || utf8.RuneCountInString(criteria.Query) > 500 || utf8.RuneCountInString(criteria.Tag) > 40 {
		return result, fault.New(422, "validation_error", "搜索参数无效")
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	q := textutil.Trim(criteria.Query)
	term := searchLike(textutil.Lower(q))
	titleMatch := `lower(n.title) LIKE ?1 ESCAPE '/'`
	tagMatch := `EXISTS(SELECT 1 FROM json_each(n.tags) tags WHERE lower(tags.value) LIKE ?1 ESCAPE '/')`
	filter := `n.owner_user_id=?2 AND k.owner_user_id=?2 AND n.deleted_at IS NULL AND k.deleted_at IS NULL`
	args := []any{term, owner}
	if q != "" {
		if criteria.TitleOnly {
			filter += " AND (" + titleMatch + ")"
		} else {
			filter += " AND (" + titleMatch + " OR " + tagMatch + ` OR lower(n.search_text) LIKE ?1 ESCAPE '/')`
		}
	}
	if criteria.Knowledge != nil && *criteria.Knowledge != "" {
		filter += " AND n.knowledge_base_id=?"
		args = append(args, *criteria.Knowledge)
	}
	if criteria.Favorite {
		filter += " AND n.favorite=1"
	}
	if criteria.Tag != "" {
		filter += " AND EXISTS(SELECT 1 FROM json_each(n.tags) tags WHERE tags.value=?)"
		args = append(args, criteria.Tag)
	}
	join := " FROM thought_notes n JOIN thought_knowledge_bases k ON k.id=n.knowledge_base_id WHERE " + filter
	if err := tx.QueryRowContext(ctx, "SELECT count(*)"+join, args...).Scan(&result.Total); err != nil {
		return result, err
	}
	pageArgs := append(slices.Clone(args), limit, offset)
	rows, err := tx.QueryContext(ctx, "SELECT n.id,k.title"+join+" ORDER BY CASE WHEN "+titleMatch+" THEN 0 WHEN "+tagMatch+" THEN 1 ELSE 2 END,n.updated_at DESC,n.id LIMIT ? OFFSET ?", pageArgs...)
	if err != nil {
		return result, err
	}
	type selected struct{ id, title string }
	selectedRows := []selected{}
	for rows.Next() {
		var row selected
		if err := rows.Scan(&row.id, &row.title); err != nil {
			rows.Close()
			return result, err
		}
		selectedRows = append(selectedRows, row)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	for _, selected := range selectedRows {
		note, _, err := loadNote(ctx, tx, owner, selected.id)
		if err != nil {
			return result, err
		}
		path := []string{}
		seen := map[string]bool{}
		parent := note.ParentID
		for parent != nil && !seen[*parent] {
			seen[*parent] = true
			var next sql.NullString
			var title string
			err := tx.QueryRowContext(ctx, "SELECT parent_id,title FROM thought_notes WHERE owner_user_id=? AND knowledge_base_id=? AND id=? AND deleted_at IS NULL", owner, note.KnowledgeID, *parent).Scan(&next, &title)
			if err == sql.ErrNoRows {
				break
			}
			if err != nil {
				return result, err
			}
			path = append([]string{title}, path...)
			parent = optional(next)
		}
		result.Items = append(result.Items, SearchHit{NoteSummary: note.NoteSummary, KnowledgeTitle: selected.title, Path: path, Snippet: snippet(note.searchText, q)})
	}
	return result, tx.Commit()
}
