package storage

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
	"github.com/google/uuid"
)

type Checkpoint struct {
	ID       string `json:"id"`
	Note     string `json:"note_id"`
	History  string `json:"history_id"`
	Name     string `json:"name"`
	Revision int64  `json:"revision"`
	Created  string `json:"created_at"`
}

func scanCheckpoint(row scanner) (Checkpoint, error) {
	var result Checkpoint
	err := row.Scan(&result.ID, &result.Note, &result.History, &result.Name, &result.Revision, &result.Created)
	if err == sql.ErrNoRows {
		return result, fault.New(404, "not_found", "快照标记不存在")
	}
	result.Created = timestamp(result.Created)
	return result, err
}

const checkpointColumns = "id,note_id,history_id,name,revision,CAST(created_at AS TEXT)"

func (s *Store) Checkpoints(ctx context.Context, owner, note string) ([]Checkpoint, error) {
	result := []Checkpoint{}
	if _, _, err := loadNote(ctx, s.db, owner, note); err != nil {
		return result, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+checkpointColumns+" FROM thought_checkpoints WHERE note_id=? ORDER BY created_at DESC,id", note)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		row, err := scanCheckpoint(rows)
		if err != nil {
			return result, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
func (s *Store) CreateCheckpoint(ctx context.Context, owner, note, request string, body knowledgetools.CheckpointInput) (Checkpoint, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return Checkpoint{}, err
	}
	defer unlock()
	hash, err := fingerprint(body)
	if err != nil {
		return Checkpoint{}, err
	}
	id := uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-checkpoint\x00"+owner+"\x00"+note+"\x00"+request)).String()
	scope := operations.Scope{Owner: owner, Kind: "thought-checkpoint-create", Resource: note, Request: request, Fingerprint: hash}
	return perform(ctx, s, scope, nil, func(tx *sql.Tx) (Checkpoint, error) {
		current, _, err := loadNote(ctx, tx, owner, note)
		if err != nil {
			return Checkpoint{}, err
		}
		if current.Deleted != nil || current.Revision != int64(body.Expected) {
			return Checkpoint{}, fault.Revision(int64(body.Expected), current.Revision, current)
		}
		if _, err := historyGet(ctx, tx, note, body.History); err != nil {
			return Checkpoint{}, err
		}
		update, err := tx.ExecContext(ctx, "UPDATE thought_notes SET revision=revision WHERE id=? AND owner_user_id=? AND revision=? AND deleted_at IS NULL", note, owner, int64(body.Expected))
		if err != nil {
			return Checkpoint{}, err
		}
		count, err := update.RowsAffected()
		if err != nil {
			return Checkpoint{}, err
		}
		if count != 1 {
			return Checkpoint{}, fault.Revision(int64(body.Expected), current.Revision, current)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO thought_checkpoints(id,note_id,history_id,name,revision,created_at) VALUES(?,?,?,?,0,?)", id, note, body.History, body.Name, now()); err != nil {
			return Checkpoint{}, err
		}
		return scanCheckpoint(tx.QueryRowContext(ctx, "SELECT "+checkpointColumns+" FROM thought_checkpoints WHERE id=? AND note_id=?", id, note))
	})
}
func (s *Store) ChangeCheckpoint(ctx context.Context, owner, note, id, request string, expected int64, name *string) (Checkpoint, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return Checkpoint{}, err
	}
	defer unlock()
	hash, err := fingerprint(map[string]any{"checkpoint_id": id, "expected_revision": expected, "name": name})
	if err != nil {
		return Checkpoint{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-checkpoint-change", Resource: note, Request: request, Fingerprint: hash}
	return perform(ctx, s, scope, nil, func(tx *sql.Tx) (Checkpoint, error) {
		if _, _, err := loadNote(ctx, tx, owner, note); err != nil {
			return Checkpoint{}, err
		}
		row, err := scanCheckpoint(tx.QueryRowContext(ctx, "SELECT "+checkpointColumns+" FROM thought_checkpoints WHERE id=? AND note_id=?", id, note))
		if err != nil {
			return row, err
		}
		if row.Revision != expected {
			return row, fault.Revision(expected, row.Revision, row)
		}
		if name == nil {
			_, err = tx.ExecContext(ctx, "DELETE FROM thought_checkpoints WHERE id=? AND note_id=? AND revision=?", id, note, expected)
			return row, err
		}
		_, err = tx.ExecContext(ctx, "UPDATE thought_checkpoints SET name=?,revision=revision+1 WHERE id=? AND note_id=? AND revision=?", *name, id, note, expected)
		if err != nil {
			return row, err
		}
		row.Name = *name
		row.Revision++
		return row, nil
	})
}
