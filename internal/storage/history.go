package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/google/uuid"
)

type HistorySnapshot struct {
	ID            string          `json:"id"`
	NoteID        string          `json:"note_id"`
	Revision      int64           `json:"revision"`
	Title         string          `json:"title"`
	Document      json.RawMessage `json:"document"`
	SchemaVersion int             `json:"schema_version"`
	Tags          []string        `json:"tags"`
	AuthorID      *string         `json:"author_id"`
	AuthorName    string          `json:"author_name"`
	Source        string          `json:"source"`
	CreatedAt     string          `json:"created_at"`
}

type HistoryList struct {
	Items      []HistorySummary `json:"items"`
	NextCursor *string          `json:"next_cursor"`
}

func (s *Store) History(ctx context.Context, owner, note string, cursor *string, limit int) (HistoryList, error) {
	result := HistoryList{Items: []HistorySummary{}}
	if limit < 1 || limit > 100 {
		return result, fault.New(422, "validation_error", "历史分页参数无效")
	}
	if _, _, err := loadNote(ctx, s.db, owner, note); err != nil {
		return result, err
	}
	filter := "note_id=?"
	args := []any{note}
	if cursor != nil {
		anchor, err := historyGet(ctx, s.db, note, *cursor)
		if err != nil {
			return result, err
		}
		filter += " AND revision<?"
		args = append(args, anchor.Revision)
	}
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, "SELECT "+historyColumns+" FROM thought_note_history WHERE "+filter+" ORDER BY revision DESC LIMIT ?", args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	snapshots := []HistorySnapshot{}
	for rows.Next() {
		item, err := scanHistory(rows)
		if err != nil {
			return result, err
		}
		snapshots = append(snapshots, item)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	for i, current := range snapshots[:min(limit, len(snapshots))] {
		label := map[string]string{"baseline": "历史起点", "create": "创建文档", "restore": "还原历史记录", "import": "导入文档"}[current.Source]
		if label == "" {
			changed := []string{}
			var previous *HistorySnapshot
			if i+1 < len(snapshots) {
				previous = &snapshots[i+1]
			}
			if previous == nil || current.Title != previous.Title {
				changed = append(changed, "标题")
			}
			different := true
			if previous != nil {
				a, _ := document.Normalize(current.Document)
				b, _ := document.Normalize(previous.Document)
				different = !equalDocument(a, b)
			}
			if different {
				changed = append(changed, "正文")
			}
			if previous == nil || !reflect.DeepEqual(current.Tags, previous.Tags) {
				changed = append(changed, "标签")
			}
			if len(changed) == 0 {
				changed = []string{"正文格式"}
			}
			label = "修改" + strings.Join(changed, "、")
		}
		result.Items = append(result.Items, HistorySummary{ID: current.ID, Revision: current.Revision, AuthorID: current.AuthorID, AuthorName: current.AuthorName, Source: current.Source, CreatedAt: current.CreatedAt, Summary: label})
	}
	if len(snapshots) > limit {
		result.NextCursor = &snapshots[limit-1].ID
	}
	return result, nil
}
func (s *Store) RestoreHistory(ctx context.Context, owner, note, id, request string, expected int64, author Author, refresh func(context.Context) error) (Note, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return Note{}, err
	}
	defer unlock()
	hash, err := fingerprint(map[string]any{"history_id": id, "expected_revision": expected})
	if err != nil {
		return Note{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-history-restore", Resource: note, Request: request, Fingerprint: hash}
	change := s.noteWrite(ctx, scope, expected+1, refresh)
	if saved, found, err := change.read(s.db); found || err != nil {
		return saved, err
	}
	current, _, err := loadNote(ctx, s.db, owner, note)
	if err != nil {
		return current, err
	}
	selected, err := historyGet(ctx, s.db, note, id)
	if err != nil {
		return Note{}, err
	}
	doc, err := document.Normalize(selected.Document)
	if err != nil {
		return Note{}, err
	}
	body := document.NoteInput{Kind: current.Kind, Title: selected.Title, KnowledgeBaseID: current.KnowledgeID, ParentID: current.ParentID, SchemaVersion: selected.SchemaVersion, Document: doc, Tags: selected.Tags, Pinned: current.Pinned, Favorite: current.Favorite, Expected: &expected}
	return s.saveNote(ctx, change, body, author, true, nil)
}

type HistorySummary struct {
	ID         string  `json:"id"`
	Revision   int64   `json:"revision"`
	AuthorID   *string `json:"author_id"`
	AuthorName string  `json:"author_name"`
	Source     string  `json:"source"`
	CreatedAt  string  `json:"created_at"`
	Summary    string  `json:"summary"`
}

func appendHistory(ctx context.Context, tx *sql.Tx, note Note, doc document.Document, author Author, source string) error {
	var authorID *string
	if author.ID != "" {
		authorID = &author.ID
	}
	name := author.Name
	if name == "" {
		name = "未知编辑者"
	}
	return insertHistorySnapshot(ctx, tx, HistorySnapshot{
		ID: uuid.NewString(), NoteID: note.ID, Revision: note.Revision, Title: note.Title,
		Document: note.Document, SchemaVersion: note.SchemaVersion, Tags: note.Tags,
		AuthorID: authorID, AuthorName: prefix(name, 120), Source: source, CreatedAt: now(),
	}, doc)
}

func insertHistorySnapshot(ctx context.Context, tx *sql.Tx, row HistorySnapshot, doc document.Document) error {
	tags, err := json.Marshal(row.Tags)
	if err != nil {
		return err
	}
	if err := operations.RequireProjectInsert(tx.ExecContext(ctx, "INSERT INTO thought_note_history(id,note_id,revision,title,document,schema_version,tags,author_id,author_name,source,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)", row.ID, row.NoteID, row.Revision, row.Title, string(row.Document), row.SchemaVersion, string(tags), row.AuthorID, row.AuthorName, row.Source, row.CreatedAt)); err != nil {
		return err
	}
	for _, asset := range fileIDs(doc) {
		if err := operations.RequireProjectInsert(tx.ExecContext(ctx, "INSERT INTO thought_history_assets(history_id,asset_id) VALUES(?,?)", row.ID, asset)); err != nil {
			return err
		}
	}
	return nil
}

const historyColumns = "id,note_id,revision,title,document,schema_version,tags,author_id,author_name,source,CAST(created_at AS TEXT)"

func scanHistory(row scanner) (HistorySnapshot, error) {
	var result HistorySnapshot
	var doc, tags string
	var author sql.NullString
	err := row.Scan(&result.ID, &result.NoteID, &result.Revision, &result.Title, &doc, &result.SchemaVersion, &tags, &author, &result.AuthorName, &result.Source, &result.CreatedAt)
	if err == sql.ErrNoRows {
		return result, fault.New(404, "not_found", "历史记录不存在")
	}
	if err != nil {
		return result, err
	}
	result.AuthorID = optional(author)
	result.CreatedAt = timestamp(result.CreatedAt)
	if err := json.Unmarshal([]byte(tags), &result.Tags); err != nil {
		return result, err
	}
	normalized, err := document.Normalize([]byte(doc))
	if err != nil {
		return result, err
	}
	result.Document, err = normalized.JSON()
	return result, err
}
func historyGet(ctx context.Context, q query, note, id string) (HistorySnapshot, error) {
	return scanHistory(q.QueryRowContext(ctx, "SELECT "+historyColumns+" FROM thought_note_history WHERE note_id=? AND id=?", note, id))
}

type HistoryDetail struct {
	Current  HistorySnapshot  `json:"current"`
	Previous *HistorySnapshot `json:"previous"`
}

func (s *Store) HistoryDetail(ctx context.Context, owner, note, id string) (HistoryDetail, error) {
	var result HistoryDetail
	if _, _, err := loadNote(ctx, s.db, owner, note); err != nil {
		return result, err
	}
	current, err := historyGet(ctx, s.db, note, id)
	if err != nil {
		return result, err
	}
	result.Current = current
	rows, err := s.db.QueryContext(ctx, "SELECT "+historyColumns+" FROM thought_note_history WHERE note_id=? AND revision<? ORDER BY revision DESC LIMIT 1", note, current.Revision)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	if rows.Next() {
		previous, err := scanHistory(rows)
		if err != nil {
			return result, err
		}
		result.Previous = &previous
	}
	return result, rows.Err()
}
