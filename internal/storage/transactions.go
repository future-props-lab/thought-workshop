package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/retention"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

type referenceOutcome struct {
	Kind, ID           string
	Expected, Revision int64
	Deleted            bool
	Assets             []string
}

func fingerprint(value any) (string, error) {
	raw, err := jsonio.PythonJSON(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
func replay[T any](ctx context.Context, q operations.Query, scope operations.Scope) (T, bool, error) {
	var result T
	raw, found, err := operations.Lookup(ctx, q, scope)
	if err != nil || !found {
		return result, found, err
	}
	err = json.Unmarshal(raw, &result)
	return result, true, err
}
func (s *Store) abort(ctx context.Context, prepared []retention.Prepared, cause error) {
	var uncertain *sqlite.CommitError
	if errors.As(cause, &uncertain) {
		return
	}
	background, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	for _, p := range prepared {
		if s.References.AbortAfterRollback(background, p) == nil {
			_ = s.References.Deliver(background, p.Owner, p.RequestID)
		}
	}
}

// perform joins the provider's mutation, all reference outcomes and its receipt
// in one business transaction. Callers hold the provider's write gate across
// validation and preparation; no paid operation runs under this gate.
func perform[T any](ctx context.Context, s *Store, scope operations.Scope, changes []referenceOutcome, write func(*sql.Tx) (T, error)) (result T, err error) {
	return performWithReceipt(ctx, s, scope, changes, write, false)
}
func performWithReceipt[T any](ctx context.Context, s *Store, scope operations.Scope, changes []referenceOutcome, write func(*sql.Tx) (T, error), eraseResult bool) (result T, err error) {
	return performBeforeWrite(ctx, s, scope, changes, nil, write, eraseResult)
}

// beforeWrite may release/reacquire the caller's gate for a bounded external
// authority check after reference preparation. The write callback must recheck
// local versions, and must not perform external calls inside its transaction.
func performBeforeWrite[T any](ctx context.Context, s *Store, scope operations.Scope, changes []referenceOutcome, beforeWrite func(context.Context) error, write func(*sql.Tx) (T, error), eraseResult bool) (result T, err error) {
	checks := transactionChecks[T]{beforeWrite: beforeWrite, read: func(q operations.Query) (T, bool, error) { return replay[T](ctx, q, scope) }}
	return performChecked(ctx, s, scope, changes, checks, write, eraseResult)
}

type transactionChecks[T any] struct {
	read         func(operations.Query) (T, bool, error)
	beforeWrite  func(context.Context) error
	beforeCommit func(context.Context) error
}

func performChecked[T any](ctx context.Context, s *Store, scope operations.Scope, changes []referenceOutcome, checks transactionChecks[T], write func(*sql.Tx) (T, error), eraseResult bool) (result T, err error) {
	if s.References == nil {
		return result, fault.New(503, "thought_retention_unavailable", "素材引用协调器尚未连接")
	}
	if saved, found, err := checks.read(s.db); found || err != nil {
		return saved, err
	}
	if err := operations.Reserve(ctx, s.db, scope); err != nil {
		return result, err
	}
	prepared := []retention.Prepared{}
	for _, change := range changes {
		request := uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-reference\x00"+scope.Owner+"\x00"+scope.Kind+"\x00"+scope.Resource+"\x00"+scope.Request+"\x00"+change.Kind+"\x00"+change.ID)).String()
		p, err := s.References.PrepareAttempt(ctx, scope.Owner, assets.ReferenceChange{RequestID: request, Kind: change.Kind, ResourceID: change.ID, Expected: change.Expected, Assets: change.Assets})
		prepared = append(prepared, p)
		if err != nil {
			s.abort(ctx, prepared, err)
			return result, err
		}
	}
	if checks.beforeWrite != nil {
		if err := checks.beforeWrite(ctx); err != nil {
			s.abort(ctx, prepared, err)
			return result, err
		}
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		if saved, found, err := checks.read(tx); found || err != nil {
			result = saved
			return err
		}
		var err error
		result, err = write(tx)
		if err != nil {
			return err
		}
		for i, p := range prepared {
			if err := s.References.Record(ctx, tx, p, changes[i].Revision, changes[i].Deleted); err != nil {
				return err
			}
		}
		if eraseResult {
			err = operations.RecordErased(ctx, tx, scope)
		} else {
			err = operations.Record(ctx, tx, scope, result)
		}
		if err == nil && checks.beforeCommit != nil {
			return checks.beforeCommit(ctx)
		}
		return err
	})
	if err != nil {
		s.abort(ctx, prepared, err)
		if checks.beforeCommit != nil {
			var zero T
			result = zero
		}
		return result, err
	}
	for _, p := range prepared {
		if err := s.References.Deliver(ctx, p.Owner, p.RequestID); err != nil {
			return result, fault.New(503, "thought_retention_unavailable", "内容已保存，素材引用结果仍待核对；请读取原操作")
		}
	}
	return result, nil
}
