package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
	"github.com/google/uuid"
)

type Template struct {
	ID          string               `json:"id"`
	Name        string               `json:"name"`
	Description string               `json:"description"`
	Document    json.RawMessage      `json:"document"`
	Kind        string               `json:"kind"`
	Multitable  *multitable.Snapshot `json:"multitable"`
	Schema      int                  `json:"schema_version"`
	Tags        []string             `json:"tags"`
	Revision    int64                `json:"revision"`
	Created     string               `json:"created_at"`
	Updated     string               `json:"updated_at"`
}

const templateColumns = "id,name,description,document,kind,multitable,schema_version,tags,revision,CAST(created_at AS TEXT),CAST(updated_at AS TEXT)"

func scanTemplate(row scanner) (Template, error) {
	var result Template
	var doc, tags string
	var table sql.NullString
	err := row.Scan(&result.ID, &result.Name, &result.Description, &doc, &result.Kind, &table, &result.Schema, &tags, &result.Revision, &result.Created, &result.Updated)
	if err == sql.ErrNoRows {
		return result, fault.New(404, "not_found", "模板不存在")
	}
	if err != nil {
		return result, err
	}
	result.Document = json.RawMessage(doc)
	if !json.Valid(result.Document) {
		return result, fault.New(500, "invalid_template", "模板文档无效")
	}
	if err := json.Unmarshal([]byte(tags), &result.Tags); err != nil {
		return result, err
	}
	if table.Valid && table.String != "null" {
		value, err := multitable.DecodeSnapshot([]byte(table.String))
		if err != nil {
			return result, err
		}
		result.Multitable = &value
	}
	result.Created = timestamp(result.Created)
	result.Updated = timestamp(result.Updated)
	return result, nil
}
func getTemplate(ctx context.Context, q query, owner, id string) (Template, error) {
	return scanTemplate(q.QueryRowContext(ctx, "SELECT "+templateColumns+" FROM thought_templates WHERE owner_user_id=? AND id=?", owner, id))
}
func (s *Store) Templates(ctx context.Context, owner string) ([]Template, error) {
	result := []Template{}
	rows, err := s.db.QueryContext(ctx, "SELECT "+templateColumns+" FROM thought_templates WHERE owner_user_id=? ORDER BY updated_at DESC,id", owner)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		row, err := scanTemplate(rows)
		if err != nil {
			return result, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
func (s *Store) SaveTemplate(ctx context.Context, owner, id, request string, body knowledgetools.TemplateInput) (Template, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return Template{}, err
	}
	defer unlock()
	create := id == ""
	if create {
		id = uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-template\x00"+owner+"\x00"+request)).String()
	}
	hash, err := fingerprint(map[string]any{"body": body, "create": create})
	if err != nil {
		return Template{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-template-save", Resource: id, Request: request, Fingerprint: hash}
	if saved, found, err := replay[Template](ctx, s.db, scope); found || err != nil {
		return saved, err
	}
	expected := int64(-1)
	prior := document.Document{}
	if !create {
		current, err := getTemplate(ctx, s.db, owner, id)
		if err != nil {
			return current, err
		}
		if body.Expected == nil {
			return Template{}, fault.New(422, "validation_error", "需要模板修订版本")
		}
		expected = int64(*body.Expected)
		if current.Revision != expected {
			return current, fault.Revision(expected, current.Revision, current)
		}
		prior, err = document.Normalize(current.Document)
		if err != nil {
			return current, err
		}
	}
	doc, err := document.Normalize(body.Document)
	if err != nil {
		return Template{}, err
	}
	doc, ids, err := s.normalizeFiles(ctx, owner, doc)
	if err != nil {
		return Template{}, err
	}
	body.Document, err = doc.JSON()
	if err != nil {
		return Template{}, err
	}
	body.Schema = 3
	tableTargets := []string{}
	if body.Multitable != nil {
		copy, err := body.Multitable.Clone()
		if err != nil {
			return Template{}, err
		}
		if err := multitable.Validate(&copy); err != nil {
			return Template{}, err
		}
		body.Multitable = &copy
		for _, id := range copy.AssetIDs() {
			if _, err := s.libraryAsset(ctx, owner, id); err != nil {
				return Template{}, err
			}
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
		tableTargets = copy.NoteIDs()
	}
	slices.Sort(ids)
	changes := []referenceOutcome{{Kind: "template", ID: id, Expected: expected, Revision: expected + 1, Assets: ids}}
	return perform(ctx, s, scope, changes, func(tx *sql.Tx) (Template, error) {
		if !create {
			current, err := getTemplate(ctx, tx, owner, id)
			if err != nil {
				return current, err
			}
			if current.Revision != expected {
				return current, fault.Revision(expected, current.Revision, current)
			}
		}
		if err := validateTargets(ctx, tx, owner, doc, prior); err != nil {
			return Template{}, err
		}
		for _, target := range tableTargets {
			if note, _, err := loadNote(ctx, tx, owner, target); err != nil {
				return Template{}, err
			} else if note.Deleted != nil {
				return Template{}, fault.New(404, "not_found", "引用文档不存在或不可访问")
			}
		}
		tags, err := json.Marshal(body.Tags)
		if err != nil {
			return Template{}, err
		}
		var tables any
		if body.Multitable != nil {
			raw, err := json.Marshal(body.Multitable)
			if err != nil {
				return Template{}, err
			}
			tables = string(raw)
		}
		if create {
			_, err = tx.ExecContext(ctx, "INSERT INTO thought_templates(id,owner_user_id,name,description,document,kind,multitable,schema_version,tags,revision,created_at,updated_at) VALUES(?,?,?,?,?,?,?,3,?,0,?,?)", id, owner, body.Name, body.Description, string(body.Document), body.Kind, tables, string(tags), now(), now())
		} else {
			_, err = tx.ExecContext(ctx, "UPDATE thought_templates SET name=?,description=?,document=?,kind=?,multitable=?,schema_version=3,tags=?,revision=revision+1,updated_at=? WHERE id=? AND owner_user_id=? AND revision=?", body.Name, body.Description, string(body.Document), body.Kind, tables, string(tags), now(), id, owner, expected)
		}
		if err != nil {
			return Template{}, err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM thought_template_assets WHERE template_id=?", id); err != nil {
			return Template{}, err
		}
		for _, asset := range ids {
			if _, err := tx.ExecContext(ctx, "INSERT INTO thought_template_assets(template_id,asset_id) VALUES(?,?)", id, asset); err != nil {
				return Template{}, err
			}
		}
		return getTemplate(ctx, tx, owner, id)
	})
}
func (s *Store) DeleteTemplate(ctx context.Context, owner, id, request string, expected int64) error {
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	hash, err := fingerprint(map[string]any{"expected_revision": expected})
	if err != nil {
		return err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-template-delete", Resource: id, Request: request, Fingerprint: hash}
	if _, found, err := replay[struct{}](ctx, s.db, scope); found || err != nil {
		return err
	}
	current, err := getTemplate(ctx, s.db, owner, id)
	if err != nil {
		return err
	}
	if current.Revision != expected {
		return fault.Revision(expected, current.Revision, current)
	}
	changes := []referenceOutcome{{Kind: "template", ID: id, Expected: expected, Revision: expected + 1, Deleted: true, Assets: []string{}}}
	_, err = perform(ctx, s, scope, changes, func(tx *sql.Tx) (struct{}, error) {
		current, err := getTemplate(ctx, tx, owner, id)
		if err != nil {
			return struct{}{}, err
		}
		if current.Revision != expected {
			return struct{}{}, fault.Revision(expected, current.Revision, current)
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM thought_templates WHERE owner_user_id=? AND id=? AND revision=?", owner, id, expected)
		return struct{}{}, err
	})
	return err
}
