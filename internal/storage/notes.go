package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/google/uuid"
)

func noteFingerprint(body document.NoteInput) (string, error) {
	return fingerprint(map[string]any{"kind": body.Kind, "title": body.Title, "knowledge_base_id": body.KnowledgeBaseID, "parent_id": body.ParentID, "schema_version": body.SchemaVersion, "document": body.Document.Value, "tags": body.Tags, "pinned": body.Pinned, "favorite": body.Favorite, "expected_revision": body.Expected, "expected_knowledge_revision": body.ExpectedKnowledge})
}
func parentExists(ctx context.Context, q query, owner, knowledge string, parent *string) error {
	if parent == nil {
		return nil
	}
	var count int
	if err := q.QueryRowContext(ctx, "SELECT count(*) FROM thought_notes WHERE owner_user_id=? AND knowledge_base_id=? AND id=? AND is_home=0 AND deleted_at IS NULL", owner, knowledge, *parent).Scan(&count); err != nil {
		return err
	}
	if count != 1 {
		return fault.New(404, "not_found", "父文档不存在")
	}
	return nil
}
func insertNote(ctx context.Context, tx *sql.Tx, owner, id string, body document.NoteInput, position int64) (Note, error) {
	raw, err := body.Document.JSON()
	if err != nil {
		return Note{}, err
	}
	tags, err := json.Marshal(body.Tags)
	if err != nil {
		return Note{}, err
	}
	stamp := now()
	err = operations.RequireProjectInsert(tx.ExecContext(ctx, "INSERT INTO thought_notes(id,owner_user_id,knowledge_base_id,parent_id,position,is_home,title,kind,document,schema_version,search_text,tags,pinned,favorite,revision,created_at,updated_at) VALUES(?,?,?,?,?,0,?,?,?,3,?,?,?,?,0,?,?)", id, owner, body.KnowledgeBaseID, body.ParentID, position, body.Title, body.Kind, string(raw), body.Document.Text(), string(tags), body.Pinned, body.Favorite, stamp, stamp))
	if err != nil {
		return Note{}, err
	}
	if err := indexAssets(ctx, tx, id, body.Document); err != nil {
		return Note{}, err
	}
	if err := indexReferences(ctx, tx, id, body.Document); err != nil {
		return Note{}, err
	}
	note, _, err := loadNote(ctx, tx, owner, id)
	return note, err
}
func (s *Store) CreateNote(ctx context.Context, owner, request string, body document.NoteInput, author Author, refresh func(context.Context) error) (Note, error) {
	return s.createNote(ctx, owner, request, body, author, false, refresh)
}
func (s *Store) CreateDocument(ctx context.Context, owner, request string, body document.NoteInput, author Author, refresh func(context.Context) error) (Note, error) {
	return s.createNote(ctx, owner, request, body, author, true, refresh)
}
func (s *Store) createNote(ctx context.Context, owner, request string, body document.NoteInput, author Author, directory bool, refresh func(context.Context) error) (Note, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return Note{}, err
	}
	defer unlock()
	if body.ExpectedKnowledge == nil || *body.ExpectedKnowledge < 0 {
		return Note{}, fault.New(422, "validation_error", "需要知识库修订版本")
	}
	hash, err := noteFingerprint(body)
	if err != nil {
		return Note{}, err
	}
	kind := "thought-note-create"
	if directory {
		kind = "thought-document-create"
	}
	id := uuid.NewSHA1(uuid.NameSpaceURL, []byte(kind+"\x00"+owner+"\x00"+request)).String()
	scope := operations.Scope{Owner: owner, Kind: kind, Resource: id, Request: request, Fingerprint: hash}
	change := s.noteWrite(ctx, scope, 0, refresh)
	if saved, found, err := change.start(ctx, s.db); found || err != nil {
		return saved, err
	}
	knowledge, err := loadKnowledge(ctx, s.db, owner, body.KnowledgeBaseID, false)
	if err != nil {
		return Note{}, err
	}
	if knowledge.Revision != *body.ExpectedKnowledge {
		return Note{}, fault.Revision(*body.ExpectedKnowledge, knowledge.Revision, knowledge)
	}
	doc, ids, err := s.normalizeFiles(ctx, owner, body.Document)
	if err != nil {
		return Note{}, err
	}
	body.Document = doc
	body.SchemaVersion = 3
	changes := []referenceOutcome{{Kind: "note", ID: id, Expected: -1, Revision: 0, Assets: ids}}
	return change.commit(ctx, s, changes, func(tx *sql.Tx) (Note, error) {
		if _, err := reserveKnowledge(ctx, tx, owner, body.KnowledgeBaseID, *body.ExpectedKnowledge, false); err != nil {
			return Note{}, err
		}
		if err := parentExists(ctx, tx, owner, body.KnowledgeBaseID, body.ParentID); err != nil {
			return Note{}, err
		}
		if err := validateTargets(ctx, tx, owner, doc, document.Document{}); err != nil {
			return Note{}, err
		}
		initial := 0
		if directory {
			initial = -1
		}
		var position int64
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(max(position),?)+1 FROM thought_notes WHERE owner_user_id=? AND knowledge_base_id=? AND parent_id IS ? AND is_home=0 AND deleted_at IS NULL", initial, owner, body.KnowledgeBaseID, body.ParentID).Scan(&position); err != nil {
			return Note{}, err
		}
		note, err := insertNote(ctx, tx, owner, id, body, position)
		if err != nil {
			return Note{}, err
		}
		if body.Kind == "multitable" {
			if err := initializeMultitable(ctx, tx, note); err != nil {
				return Note{}, err
			}
		}
		if err := appendHistory(ctx, tx, note, doc, author, "create"); err != nil {
			return Note{}, err
		}
		return note, nil
	})
}

func equalDocument(left, right document.Document) bool {
	a, _ := left.JSON()
	b, _ := right.JSON()
	var first, second any
	if json.Unmarshal(a, &first) != nil || json.Unmarshal(b, &second) != nil {
		return false
	}
	return reflect.DeepEqual(first, second)
}

// Creation, replacement, operations and history restore each keep their own
// input fingerprint. A retry reads the version recorded by that operation.
func (s *Store) noteWrite(ctx context.Context, scope operations.Scope, revision int64, refresh func(context.Context) error) knowledgeWrite[Note] {
	return newKnowledgeWrite(ctx, scope, refresh, func(q operations.Query, saved Note) error {
		if saved.ID != scope.Resource || saved.KnowledgeID == "" || (revision == 0 && saved.Home) || saved.Revision != revision || saved.Deleted != nil {
			return fault.New(503, "invalid_note_receipt", "文档回执不匹配")
		}
		var active bool
		if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM thought_notes n
            JOIN thought_knowledge_bases k ON k.id=n.knowledge_base_id AND k.owner_user_id=n.owner_user_id
            WHERE n.owner_user_id=? AND n.id=? AND n.knowledge_base_id=? AND n.deleted_at IS NULL AND k.deleted_at IS NULL)`, scope.Owner, scope.Resource, saved.KnowledgeID).Scan(&active); err != nil {
			return err
		}
		if !active {
			return fault.New(404, "not_found", "文档不存在")
		}
		return confirmedReferences(s.References.CheckDelivery(ctx, q, scope.Owner, scope.Resource, revision, "note"))
	})
}

func (s *Store) PutNote(ctx context.Context, owner, id, request string, body document.NoteInput, author Author, refresh func(context.Context) error) (Note, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return Note{}, err
	}
	defer unlock()
	hash, err := noteFingerprint(body)
	if err != nil {
		return Note{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-note-save", Resource: id, Request: request, Fingerprint: hash}
	if body.Expected == nil || *body.Expected < 0 {
		return Note{}, fault.New(422, "validation_error", "需要笔记修订版本")
	}
	change := s.noteWrite(ctx, scope, *body.Expected+1, refresh)
	return s.saveNote(ctx, change, body, author, false, nil)
}
func (s *Store) EditNote(ctx context.Context, owner, id string, batch document.Batch, author Author, refresh func(context.Context) error) (Note, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return Note{}, err
	}
	defer unlock()
	hash, err := batch.Fingerprint()
	if err != nil {
		return Note{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought", Resource: id, Request: batch.Request, Fingerprint: hash}
	change := s.noteWrite(ctx, scope, int64(batch.Expected)+1, refresh)
	if saved, found, err := change.read(s.db); found || err != nil {
		return saved, err
	}
	current, doc, err := loadNote(ctx, s.db, owner, id)
	if err != nil {
		return current, err
	}
	expected := int64(batch.Expected)
	if current.Revision != expected {
		return current, fault.Revision(expected, current.Revision, current)
	}
	candidate, err := doc.Apply(batch)
	if err != nil {
		return Note{}, err
	}
	body := document.NoteInput{Kind: current.Kind, Title: current.Title, KnowledgeBaseID: current.KnowledgeID, ParentID: current.ParentID, SchemaVersion: current.SchemaVersion, Document: candidate, Tags: current.Tags, Pinned: current.Pinned, Favorite: current.Favorite, Expected: &expected}
	return s.saveNote(ctx, change, body, author, false, nil)
}

type noteWriteGuard func(context.Context, tableQuery, Note, document.Document) error

func (s *Store) saveNote(ctx context.Context, change knowledgeWrite[Note], body document.NoteInput, author Author, restoring bool, guard noteWriteGuard) (Note, error) {
	scope := change.scope
	if guard != nil {
		current, doc, err := loadNote(ctx, s.db, scope.Owner, scope.Resource)
		if err != nil {
			return current, err
		}
		if err := guard(ctx, s.db, current, doc); err != nil {
			return current, err
		}
	}
	if saved, found, err := change.start(ctx, s.db); found || err != nil {
		return saved, err
	}
	if body.Expected == nil || *body.Expected < 0 {
		return Note{}, fault.New(422, "validation_error", "需要笔记修订版本")
	}
	expected := *body.Expected
	current, previous, err := loadNote(ctx, s.db, scope.Owner, scope.Resource)
	if err != nil {
		return current, err
	}
	if body.Kind != current.Kind {
		return Note{}, fault.New(422, "thought_error", "不能改变文档类型")
	}
	if current.Kind == "multitable" && !equalDocument(previous, body.Document) {
		return Note{}, fault.New(422, "thought_error", "请使用多维表格操作接口编辑数据")
	}
	if current.Deleted != nil {
		return Note{}, fault.New(409, "note_deleted", "请先恢复笔记")
	}
	if current.Revision != expected {
		return current, fault.Revision(expected, current.Revision, current)
	}
	if current.KnowledgeID != body.KnowledgeBaseID || !reflect.DeepEqual(current.ParentID, body.ParentID) {
		return Note{}, fault.New(422, "thought_error", "请使用目录移动操作修改文档归属")
	}
	doc, ids, err := s.normalizeFiles(ctx, scope.Owner, body.Document)
	if err != nil {
		return Note{}, err
	}
	body.Document = doc
	body.SchemaVersion = 3
	pins, err := s.notePins(ctx, scope.Owner, scope.Resource, ids)
	if err != nil {
		return Note{}, err
	}
	changes := []referenceOutcome{{Kind: "note", ID: scope.Resource, Expected: expected, Revision: expected + 1, Assets: pins}}
	return change.commit(ctx, s, changes, func(tx *sql.Tx) (Note, error) {
		fresh, old, err := loadNote(ctx, tx, scope.Owner, scope.Resource)
		if err != nil {
			return fresh, err
		}
		if guard != nil {
			if err := guard(ctx, tx, fresh, old); err != nil {
				return fresh, err
			}
		}
		if fresh.Deleted != nil {
			return fresh, fault.New(409, "note_deleted", "请先恢复笔记")
		}
		if fresh.Revision != expected {
			return fresh, fault.Revision(expected, fresh.Revision, fresh)
		}
		if err := validateTargets(ctx, tx, scope.Owner, doc, old); err != nil {
			return Note{}, err
		}
		if err := parentExists(ctx, tx, scope.Owner, body.KnowledgeBaseID, body.ParentID); err != nil {
			return Note{}, err
		}
		raw, err := doc.JSON()
		if err != nil {
			return Note{}, err
		}
		tags, err := json.Marshal(body.Tags)
		if err != nil {
			return Note{}, err
		}
		err = operations.RequireProjectUpdate(tx.ExecContext(ctx, "UPDATE thought_notes SET title=?,document=?,schema_version=3,search_text=?,tags=?,pinned=?,favorite=?,revision=revision+1,updated_at=? WHERE owner_user_id=? AND id=? AND revision=? AND deleted_at IS NULL", body.Title, string(raw), doc.Text(), string(tags), body.Pinned, body.Favorite, now(), scope.Owner, scope.Resource, expected))
		if err != nil {
			return Note{}, err
		}
		if err := indexAssets(ctx, tx, scope.Resource, doc); err != nil {
			return Note{}, err
		}
		if err := indexReferences(ctx, tx, scope.Resource, doc); err != nil {
			return Note{}, err
		}
		result, _, err := loadNote(ctx, tx, scope.Owner, scope.Resource)
		if err != nil {
			return result, err
		}
		if restoring || fresh.Title != body.Title || !equalDocument(old, doc) || fresh.SchemaVersion != 3 || !reflect.DeepEqual(fresh.Tags, body.Tags) {
			source := "edit"
			if restoring {
				source = "restore"
			}
			if err := appendHistory(ctx, tx, result, doc, author, source); err != nil {
				return Note{}, err
			}
		}
		if err := operations.RequireProjectUpdate(tx.ExecContext(ctx, "UPDATE thought_knowledge_bases SET updated_at=? WHERE owner_user_id=? AND id=? AND deleted_at IS NULL", now(), scope.Owner, body.KnowledgeBaseID)); err != nil {
			return Note{}, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE thought_publications SET updated_at=? WHERE active=1 AND EXISTS(SELECT 1 FROM thought_published_articles a WHERE a.publication_id=thought_publications.id AND a.note_id=? AND a.active=1)", now(), scope.Resource); err != nil {
			return Note{}, err
		}
		return result, nil
	})
}
