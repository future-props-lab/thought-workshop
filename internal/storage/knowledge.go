package storage

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/google/uuid"
)

func (s *Store) CreateKnowledge(ctx context.Context, owner, request string, body document.KnowledgeInput, author Author) (KnowledgeBase, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return KnowledgeBase{}, err
	}
	defer unlock()
	hash, err := fingerprint(body)
	if err != nil {
		return KnowledgeBase{}, err
	}
	id := uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-knowledge-create\x00"+owner+"\x00"+request)).String()
	home := uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-knowledge-home\x00"+id)).String()
	scope := operations.Scope{Owner: owner, Kind: "thought-knowledge-create", Resource: id, Request: request, Fingerprint: hash}
	if result, found, err := replay[KnowledgeBase](ctx, s.db, scope); found || err != nil {
		return result, err
	}
	cover, err := s.cover(ctx, owner, body.CoverID)
	if err != nil {
		return KnowledgeBase{}, err
	}
	changes := []referenceOutcome{{Kind: "knowledge-base", ID: id, Expected: -1, Revision: 0, Assets: cover}, {Kind: "note", ID: home, Expected: -1, Revision: 0, Assets: []string{}}}
	return perform(ctx, s, scope, changes, func(tx *sql.Tx) (KnowledgeBase, error) {
		stamp := now()
		_, err := tx.ExecContext(ctx, "INSERT INTO thought_knowledge_bases(id,owner_user_id,title,description,cover_asset_id,home_note_id,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,0,?,?)", id, owner, body.Title, body.Description, body.CoverID, home, stamp, stamp)
		if err != nil {
			return KnowledgeBase{}, err
		}
		doc := document.Empty()
		raw, err := doc.JSON()
		if err != nil {
			return KnowledgeBase{}, err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO thought_notes(id,owner_user_id,knowledge_base_id,position,is_home,title,kind,document,schema_version,search_text,tags,pinned,favorite,revision,created_at,updated_at) VALUES(?,?,?,0,1,'首页','note',?,2,'','[]',0,0,0,?,?)", home, owner, id, string(raw), stamp, stamp)
		if err != nil {
			return KnowledgeBase{}, err
		}
		note, _, err := loadNote(ctx, tx, owner, home)
		if err != nil {
			return KnowledgeBase{}, err
		}
		if err := appendHistory(ctx, tx, note, doc, author, "create"); err != nil {
			return KnowledgeBase{}, err
		}
		return loadKnowledge(ctx, tx, owner, id, false)
	})
}
func reserveKnowledge(ctx context.Context, tx *sql.Tx, owner, id string, expected int64, includeDeleted bool) (KnowledgeBase, error) {
	current, err := loadKnowledge(ctx, tx, owner, id, includeDeleted)
	if err != nil {
		return current, err
	}
	if expected < 0 {
		return current, fault.New(422, "validation_error", "需要有效的知识库修订版本")
	}
	if current.Revision != expected {
		return current, fault.Revision(expected, current.Revision, current)
	}
	changed, err := tx.ExecContext(ctx, "UPDATE thought_knowledge_bases SET revision=revision+1,updated_at=? WHERE owner_user_id=? AND id=? AND revision=?", now(), owner, id, expected)
	if err != nil {
		return current, err
	}
	count, err := changed.RowsAffected()
	if err != nil {
		return current, err
	}
	if count != 1 {
		return current, fault.New(409, "revision_conflict", "知识库目录已更新")
	}
	return loadKnowledge(ctx, tx, owner, id, includeDeleted)
}
func (s *Store) PutKnowledge(ctx context.Context, owner, id, request string, body document.KnowledgeInput) (KnowledgeBase, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return KnowledgeBase{}, err
	}
	defer unlock()
	if body.Expected == nil || *body.Expected < 0 {
		return KnowledgeBase{}, fault.New(422, "validation_error", "需要知识库修订版本")
	}
	expected := int64(*body.Expected)
	hash, err := fingerprint(body)
	if err != nil {
		return KnowledgeBase{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-knowledge-save", Resource: id, Request: request, Fingerprint: hash}
	if result, found, err := replay[KnowledgeBase](ctx, s.db, scope); found || err != nil {
		return result, err
	}
	current, err := loadKnowledge(ctx, s.db, owner, id, false)
	if err != nil {
		return current, err
	}
	if current.Revision != expected {
		return current, fault.Revision(expected, current.Revision, current)
	}
	cover, err := s.cover(ctx, owner, body.CoverID)
	if err != nil {
		return KnowledgeBase{}, err
	}
	changes := []referenceOutcome{{Kind: "knowledge-base", ID: id, Expected: expected, Revision: expected + 1, Assets: cover}}
	return perform(ctx, s, scope, changes, func(tx *sql.Tx) (KnowledgeBase, error) {
		if _, err := reserveKnowledge(ctx, tx, owner, id, expected, false); err != nil {
			return KnowledgeBase{}, err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE thought_knowledge_bases SET title=?,description=?,cover_asset_id=? WHERE owner_user_id=? AND id=?", body.Title, body.Description, body.CoverID, owner, id); err != nil {
			return KnowledgeBase{}, err
		}
		return loadKnowledge(ctx, tx, owner, id, false)
	})
}
