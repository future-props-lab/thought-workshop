package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
	"github.com/google/uuid"
)

type SavedFilter struct {
	ID       string                  `json:"id"`
	Name     string                  `json:"name"`
	Criteria knowledgetools.Criteria `json:"criteria"`
	Revision int64                   `json:"revision"`
}

func scanFilter(row scanner) (SavedFilter, error) {
	var result SavedFilter
	var raw string
	err := row.Scan(&result.ID, &result.Name, &raw, &result.Revision)
	if err == sql.ErrNoRows {
		return result, fault.New(404, "not_found", "筛选不存在")
	}
	if err != nil {
		return result, err
	}
	result.Criteria, err = knowledgetools.DecodeCriteria([]byte(raw))
	return result, err
}
func (s *Store) Filters(ctx context.Context, owner, user string) ([]SavedFilter, error) {
	result := []SavedFilter{}
	rows, err := s.db.QueryContext(ctx, "SELECT id,name,criteria,revision FROM thought_saved_filters WHERE owner_user_id=? AND user_id=? ORDER BY name,id", owner, user)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		row, err := scanFilter(rows)
		if err != nil {
			return result, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
func (s *Store) SaveFilter(ctx context.Context, owner, user, id, request string, body knowledgetools.FilterInput) (SavedFilter, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return SavedFilter{}, err
	}
	defer unlock()
	create := id == ""
	if create {
		id = uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-filter\x00"+owner+"\x00"+user+"\x00"+request)).String()
	}
	hash, err := fingerprint(map[string]any{"user_id": user, "body": body, "create": create})
	if err != nil {
		return SavedFilter{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-filter-save", Resource: id, Request: request, Fingerprint: hash}
	return perform(ctx, s, scope, nil, func(tx *sql.Tx) (SavedFilter, error) {
		if body.Criteria.Knowledge != nil && *body.Criteria.Knowledge != "" {
			if _, err := loadKnowledge(ctx, tx, owner, *body.Criteria.Knowledge, false); err != nil {
				return SavedFilter{}, err
			}
		}
		raw, err := json.Marshal(body.Criteria)
		if err != nil {
			return SavedFilter{}, err
		}
		if create {
			_, err = tx.ExecContext(ctx, "INSERT INTO thought_saved_filters(id,owner_user_id,user_id,name,criteria,revision) VALUES(?,?,?,?,?,0)", id, owner, user, body.Name, string(raw))
		} else {
			current, err := scanFilter(tx.QueryRowContext(ctx, "SELECT id,name,criteria,revision FROM thought_saved_filters WHERE owner_user_id=? AND user_id=? AND id=?", owner, user, id))
			if err != nil {
				return current, err
			}
			if body.Expected == nil {
				return current, fault.New(422, "validation_error", "需要筛选修订版本")
			}
			if int64(*body.Expected) != current.Revision {
				return current, fault.Revision(int64(*body.Expected), current.Revision, current)
			}
			_, err = tx.ExecContext(ctx, "UPDATE thought_saved_filters SET name=?,criteria=?,revision=revision+1 WHERE owner_user_id=? AND user_id=? AND id=? AND revision=?", body.Name, string(raw), owner, user, id, int64(*body.Expected))
			if err != nil {
				return current, err
			}
		}
		if err != nil {
			return SavedFilter{}, err
		}
		return scanFilter(tx.QueryRowContext(ctx, "SELECT id,name,criteria,revision FROM thought_saved_filters WHERE owner_user_id=? AND user_id=? AND id=?", owner, user, id))
	})
}
func (s *Store) DeleteFilter(ctx context.Context, owner, user, id, request string, expected int64) error {
	unlock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	hash, err := fingerprint(map[string]any{"user_id": user, "expected_revision": expected})
	if err != nil {
		return err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-filter-delete", Resource: id, Request: request, Fingerprint: hash}
	_, err = perform(ctx, s, scope, nil, func(tx *sql.Tx) (struct{}, error) {
		current, err := scanFilter(tx.QueryRowContext(ctx, "SELECT id,name,criteria,revision FROM thought_saved_filters WHERE owner_user_id=? AND user_id=? AND id=?", owner, user, id))
		if err != nil {
			return struct{}{}, err
		}
		if current.Revision != expected {
			return struct{}{}, fault.Revision(expected, current.Revision, current)
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM thought_saved_filters WHERE owner_user_id=? AND user_id=? AND id=? AND revision=?", owner, user, id, expected)
		return struct{}{}, err
	})
	return err
}

type Reading struct {
	knowledgetools.ReadingInput
	Visited string `json:"visited_at"`
}

func scanReading(row scanner) (Reading, error) {
	var result Reading
	var raw string
	err := row.Scan(&result.Resource, &result.Title, &raw, &result.Visited)
	if err != nil {
		return result, err
	}
	err = json.Unmarshal([]byte(raw), &result.Position)
	result.Visited = timestamp(result.Visited)
	return result, err
}

var officialResource = regexp.MustCompile(`^official/[a-z0-9-]{1,100}/[a-z0-9-]{1,100}$`)

func readingResource(ctx context.Context, q query, owner, id string) (string, error) {
	if len(id) >= 9 && id[:9] == "official/" {
		if !officialResource.MatchString(id) {
			return "", fault.New(422, "thought_error", "官方文档标识无效")
		}
		return "", nil
	}
	var title string
	err := q.QueryRowContext(ctx, "SELECT n.title FROM thought_notes n JOIN thought_knowledge_bases k ON k.id=n.knowledge_base_id WHERE n.id=? AND n.owner_user_id=? AND k.owner_user_id=? AND n.deleted_at IS NULL AND k.deleted_at IS NULL", id, owner, owner).Scan(&title)
	if err == sql.ErrNoRows {
		return "", fault.New(404, "not_found", "文档不存在")
	}
	return title, err
}
func (s *Store) Reading(ctx context.Context, owner, user, id string) (*Reading, error) {
	if _, err := readingResource(ctx, s.db, owner, id); err != nil {
		return nil, err
	}
	row, err := scanReading(s.db.QueryRowContext(ctx, "SELECT resource_id,title,position,CAST(visited_at AS TEXT) FROM thought_reading_states WHERE owner_user_id=? AND user_id=? AND resource_id=?", owner, user, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &row, err
}
func (s *Store) RecordReading(ctx context.Context, owner, user string, body knowledgetools.ReadingInput) (Reading, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return Reading{}, err
	}
	defer unlock()
	var result Reading
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		title, err := readingResource(ctx, tx, owner, body.Resource)
		if err != nil {
			return err
		}
		if title != "" {
			body.Title = title
		}
		raw, err := json.Marshal(body.Position)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO thought_reading_states(id,owner_user_id,user_id,resource_id,title,position,visited_at) VALUES(?,?,?,?,?,?,?) ON CONFLICT(owner_user_id,user_id,resource_id) DO UPDATE SET title=excluded.title,position=excluded.position,visited_at=excluded.visited_at", uuid.NewString(), owner, user, body.Resource, body.Title, string(raw), now())
		if err != nil {
			return err
		}
		result, err = scanReading(tx.QueryRowContext(ctx, "SELECT resource_id,title,position,CAST(visited_at AS TEXT) FROM thought_reading_states WHERE owner_user_id=? AND user_id=? AND resource_id=?", owner, user, body.Resource))
		return err
	})
	return result, err
}
func (s *Store) RecentReading(ctx context.Context, owner, user string) ([]Reading, error) {
	result := []Reading{}
	rows, err := s.db.QueryContext(ctx, `SELECT r.resource_id,COALESCE(n.title,r.title),r.position,CAST(r.visited_at AS TEXT) FROM thought_reading_states r LEFT JOIN thought_notes n ON n.id=r.resource_id AND n.owner_user_id=? AND n.deleted_at IS NULL AND EXISTS(SELECT 1 FROM thought_knowledge_bases k WHERE k.id=n.knowledge_base_id AND k.owner_user_id=? AND k.deleted_at IS NULL) WHERE r.owner_user_id=? AND r.user_id=? AND (substr(r.resource_id,1,9)='official/' OR n.id IS NOT NULL) ORDER BY r.visited_at DESC,r.id LIMIT 50`, owner, owner, owner, user)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		row, err := scanReading(rows)
		if err != nil {
			return result, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
