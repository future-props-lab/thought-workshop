package storage

import (
	"context"
	"database/sql"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
)

// knowledgeWrite keeps receipt checks and authorization identical before
// reference preparation, inside the transaction and just before commit.
// The caller holds the store gate across start, local validation and commit.
type knowledgeWrite[T any] struct {
	scope       operations.Scope
	eraseResult bool
	refresh     func(context.Context) error
	read        func(operations.Query) (T, bool, error)
}

func newKnowledgeWrite[T any](ctx context.Context, scope operations.Scope, refresh func(context.Context) error,
	validate func(operations.Query, T) error) knowledgeWrite[T] {
	read := operations.AuthorizedReplay(ctx, scope, refresh, func(ctx context.Context, q operations.Query, scope operations.Scope) (T, bool, error) {
		var zero T
		saved, found, err := replay[T](ctx, q, scope)
		if err != nil || !found {
			return zero, found, err
		}
		if err := validate(q, saved); err != nil {
			return zero, true, err
		}
		return saved, true, nil
	})
	return knowledgeWrite[T]{scope: scope, refresh: refresh, read: read}
}

func (op knowledgeWrite[T]) start(ctx context.Context, q operations.Query) (T, bool, error) {
	saved, found, err := op.read(q)
	if err == nil && !found {
		err = op.refresh(ctx)
	}
	return saved, found, err
}

func (op knowledgeWrite[T]) commit(ctx context.Context, s *Store, changes []referenceOutcome, write func(*sql.Tx) (T, error)) (T, error) {
	checks := transactionChecks[T]{read: op.read, beforeCommit: op.refresh}
	return performChecked(ctx, s, op.scope, changes, checks, func(tx *sql.Tx) (T, error) {
		if err := op.refresh(ctx); err != nil {
			var zero T
			return zero, err
		}
		return write(tx)
	}, op.eraseResult)
}
