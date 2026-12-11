package storage

import (
	"context"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/protocol"
)

// EditorFlush permits saving existing note/table documents only. Creating,
// importing, deleting or starting background work is never a save-barrier flush.
func EditorFlush(method, path string) bool {
	const prefix = "/v1/thought-workshop/notes/"
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(path, prefix), "/")
	if len(parts) == 1 && parts[0] != "" && method == "PUT" {
		return true
	}
	if len(parts) == 2 && parts[0] != "" && parts[1] == "operations" && method == "POST" {
		return true
	}
	return len(parts) == 3 && parts[0] != "" && parts[1] == "multitable" && parts[2] == "operations" && method == "POST"
}

// LifecycleBlockers reads only the Thought provider's declared ledgers. A
// terminal-looking local cancellation cannot settle an unknown external sync.
func (s *Store) LifecycleBlockers(ctx context.Context) ([]protocol.LifecycleBlocker, error) {
	if err := s.RecoverImportsExclusive(ctx); err != nil {
		return nil, err
	}
	if err := s.References.ResumePending(ctx); err != nil {
		return nil, err
	}
	result := []protocol.LifecycleBlocker{}
	states, err := s.uploadLifecycleBlockers(ctx)
	if err != nil {
		return nil, err
	}
	for _, state := range states {
		result = append(result, protocol.LifecycleBlocker{Kind: "thought_upload_intents", Error: state})
	}
	for _, check := range []struct{ table, column, terminal string }{
		{"thought_archive_imports", "state", "'published','discarded'"},
		{"thought_community_upload_intents", "state", "'published','discarded'"},
		{"thought_reference_mutations", "state", "'delivered','aborted'"},
		{"thought_sync_tasks", "status", "'succeeded','cancelled','failed','conflict','preview'"},
	} {
		rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT "+check.column+" FROM "+check.table+" WHERE "+check.column+" NOT IN ("+check.terminal+")")
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var value string
			if err := rows.Scan(&value); err != nil {
				rows.Close()
				return nil, err
			}
			result = append(result, protocol.LifecycleBlocker{Kind: check.table, Error: value})
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}
