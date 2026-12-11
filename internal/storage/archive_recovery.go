package storage

import (
	"context"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
)

type pendingThoughtImport struct {
	owner, state string
	key          assets.ArchiveKey
}

func (s *Store) pendingThoughtImports(ctx context.Context, exclusive bool) ([]pendingThoughtImport, error) {
	states := "'commit','abort'"
	if exclusive {
		states += ",'staging','retry'"
	}
	rows, err := s.db.QueryContext(ctx, "SELECT owner_user_id,batch_id,source_sha256,state FROM thought_archive_imports WHERE state IN ("+states+") ORDER BY updated_at,batch_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []pendingThoughtImport{}
	for rows.Next() {
		var item pendingThoughtImport
		if err := rows.Scan(&item.owner, &item.key.BatchID, &item.key.SourceSHA, &item.state); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
func (s *Store) resumeThoughtImportsLocked(ctx context.Context) error {
	items, err := s.pendingThoughtImports(ctx, false)
	if err != nil {
		return err
	}
	for _, item := range items {
		if _, err := s.deliverThoughtImport(ctx, item.owner, item.key); err != nil {
			return err
		}
	}
	return nil
}

// RecoverImportsExclusive requires the application's lifetime OS lock. An old
// staging transaction can no longer commit. Known source commits are delivered
// from their stored plan or old provider receipt, never recreated as uploads.
func (s *Store) RecoverImportsExclusive(ctx context.Context) error {
	select {
	case s.writes <- struct{}{}:
		defer func() { <-s.writes }()
	case <-ctx.Done():
		return ctx.Err()
	}
	items, err := s.pendingThoughtImports(ctx, true)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.state == "staging" || item.state == "retry" {
			if err := s.abortThoughtImport(item.owner, item.key); err != nil {
				return err
			}
		} else {
			if _, err := s.deliverThoughtImport(ctx, item.owner, item.key); err != nil {
				return err
			}
		}
	}
	return nil
}
func (s *Store) ResumeImportOutcomes(ctx context.Context) error {
	select {
	case s.writes <- struct{}{}:
		defer func() { <-s.writes }()
	default:
		return nil
	}
	return s.resumeThoughtImportsLocked(ctx)
}
func (s *Store) RunImportOutcomes(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = s.ResumeImportOutcomes(ctx)
		}
	}
}
