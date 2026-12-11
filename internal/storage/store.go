// Package storage owns Thought business state and its transaction boundaries.
package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
)

type Store struct {
	SourceUploads *SourceUploadHistory
	db            *sql.DB
	Assets        *assets.Store
	References    *retention.Source
	writes        chan struct{}
	backups       chan struct{}
}

func New(db *sql.DB, files *assets.Store, refs *retention.Source) *Store {
	return &Store{db: db, Assets: files, References: refs, writes: make(chan struct{}, 1), backups: make(chan struct{}, 2)}
}

type Author struct{ ID, Name string }
type NoteSummary struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Title       string   `json:"title"`
	KnowledgeID string   `json:"knowledge_base_id"`
	ParentID    *string  `json:"parent_id"`
	Position    int64    `json:"position"`
	Home        bool     `json:"is_home"`
	Tags        []string `json:"tags"`
	Pinned      bool     `json:"pinned"`
	Favorite    bool     `json:"favorite"`
	Deleted     *string  `json:"deleted_at"`
	Revision    int64    `json:"revision"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
	Excerpt     string   `json:"excerpt"`
}
type Note struct {
	NoteSummary
	searchText    string
	SchemaVersion int             `json:"schema_version"`
	Document      json.RawMessage `json:"document"`
}
type KnowledgeBase struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	CoverID     *string `json:"cover_asset_id"`
	HomeID      string  `json:"home_note_id"`
	Revision    int64   `json:"revision"`
	Deleted     *string `json:"deleted_at"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   string  `json:"updated_at"`
	Count       int64   `json:"document_count"`
	Preview     any     `json:"preview"`
}
type query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func now() string {
	return time.Now().UTC().Truncate(time.Microsecond).Format("2006-01-02 15:04:05.000000")
}
func timestamp(value string) string {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC().Format("2006-01-02T15:04:05.000000Z")
		}
	}
	return value
}
func optional(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	return &value.String
}
func prefix(value string, maximum int) string {
	runes := []rune(value)
	return string(runes[:min(maximum, len(runes))])
}
func (s *Store) lock(ctx context.Context) (func(), error) {
	select {
	case s.writes <- struct{}{}:
		if err := s.resumeThoughtImportsLocked(ctx); err != nil {
			<-s.writes
			return nil, err
		}
		return func() { <-s.writes }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

const noteColumns = "n.id,n.kind,n.title,n.knowledge_base_id,n.parent_id,n.position,n.is_home,n.tags,n.pinned,n.favorite,CAST(n.deleted_at AS TEXT),n.revision,CAST(n.created_at AS TEXT),CAST(n.updated_at AS TEXT),n.search_text,n.schema_version,n.document"

type scanner interface{ Scan(...any) error }

func scanNote(row scanner) (Note, document.Document, error) {
	var result Note
	var parent, deleted sql.NullString
	var tags, raw, search string
	err := row.Scan(&result.ID, &result.Kind, &result.Title, &result.KnowledgeID, &parent, &result.Position, &result.Home, &tags, &result.Pinned, &result.Favorite, &deleted, &result.Revision, &result.CreatedAt, &result.UpdatedAt, &search, &result.SchemaVersion, &raw)
	if err == sql.ErrNoRows {
		return result, document.Document{}, fault.New(404, "not_found", "笔记不存在")
	}
	if err != nil {
		return result, document.Document{}, err
	}
	if err := json.Unmarshal([]byte(tags), &result.Tags); err != nil {
		return result, document.Document{}, err
	}
	doc, err := document.ReadStored([]byte(raw))
	if err != nil {
		return result, doc, err
	}
	result.Document, err = doc.JSON()
	if err != nil {
		return result, doc, err
	}
	result.ParentID = optional(parent)
	if deleted.Valid {
		v := timestamp(deleted.String)
		result.Deleted = &v
	}
	result.CreatedAt, result.UpdatedAt = timestamp(result.CreatedAt), timestamp(result.UpdatedAt)
	result.Excerpt = prefix(search, 240)
	result.searchText = search
	return result, doc, nil
}
func loadNote(ctx context.Context, q query, owner, id string) (Note, document.Document, error) {
	return scanNote(q.QueryRowContext(ctx, "SELECT "+noteColumns+" FROM thought_notes n JOIN thought_knowledge_bases k ON k.id=n.knowledge_base_id WHERE n.owner_user_id=? AND k.owner_user_id=? AND n.id=? AND k.deleted_at IS NULL", owner, owner, id))
}
func loadKnowledge(ctx context.Context, q query, owner, id string, includeDeleted bool) (KnowledgeBase, error) {
	var result KnowledgeBase
	var deleted, cover sql.NullString
	filter := ""
	if !includeDeleted {
		filter = " AND k.deleted_at IS NULL"
	}
	err := q.QueryRowContext(ctx, "SELECT k.id,k.title,k.description,k.cover_asset_id,k.home_note_id,k.revision,CAST(k.deleted_at AS TEXT),CAST(k.created_at AS TEXT),CAST(k.updated_at AS TEXT),(SELECT count(*) FROM thought_notes n WHERE n.knowledge_base_id=k.id AND n.owner_user_id=k.owner_user_id AND n.is_home=0 AND n.deleted_at IS NULL) FROM thought_knowledge_bases k WHERE k.owner_user_id=? AND k.id=?"+filter, owner, id).Scan(&result.ID, &result.Title, &result.Description, &cover, &result.HomeID, &result.Revision, &deleted, &result.CreatedAt, &result.UpdatedAt, &result.Count)
	if err == sql.ErrNoRows {
		return result, fault.New(404, "not_found", "知识库不存在")
	}
	if err != nil {
		return result, err
	}
	result.CoverID = optional(cover)
	if deleted.Valid {
		v := timestamp(deleted.String)
		result.Deleted = &v
	}
	result.CreatedAt, result.UpdatedAt = timestamp(result.CreatedAt), timestamp(result.UpdatedAt)
	return result, nil
}
func (s *Store) GetNote(ctx context.Context, owner, id string) (Note, error) {
	result, _, err := loadNote(ctx, s.db, owner, id)
	return result, err
}
func (s *Store) GetKnowledge(ctx context.Context, owner, id string) (KnowledgeBase, error) {
	return loadKnowledge(ctx, s.db, owner, id, false)
}
