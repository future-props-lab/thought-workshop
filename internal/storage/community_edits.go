package storage

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/community"
	"github.com/future-props-lab/thought-workshop/internal/document"
)

func (s *Store) SaveCommunityNote(ctx context.Context, access CommunityAccess, id, note, request string, body community.NotePut, author Author) (CommunityNote, error) {
	result := CommunityNote{}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return result, err
	}
	defer unlock()
	pub, err := getPublication(ctx, s.db, id, true)
	if err != nil {
		return result, err
	}
	authorized, err := articleRole(ctx, s.db, pub, access.Actor, note, false, community.Edit)
	if err != nil {
		return result, err
	}
	raw, err := json.Marshal(map[string]any{"kind": authorized.Note.Kind, "knowledge_base_id": authorized.Note.KnowledgeID, "parent_id": authorized.Note.ParentID, "expected_revision": body.Expected, "title": body.Title, "document": body.Document, "schema_version": body.Schema, "tags": body.Tags, "pinned": authorized.Note.Pinned, "favorite": authorized.Note.Favorite})
	if err != nil {
		return result, err
	}
	candidate, err := document.ParseNote("ThoughtNotePut", raw)
	if err != nil {
		return result, err
	}
	hash, err := fingerprint(map[string]any{"publication_id": id, "actor_id": access.Actor.UserID, "body": body})
	if err != nil {
		return result, err
	}
	scope := operations.Scope{Owner: pub.Owner, Kind: "thought-community-note-save", Resource: note, Request: request, Fingerprint: hash}
	visibleIDs := map[string]bool{}
	lastRole, lastPermission := authorized.Role, authorized.Revision
	project := func(value Note) Note {
		if value.ParentID != nil && !visibleIDs[*value.ParentID] {
			value.ParentID = nil
		}
		return value
	}
	guard := func(ctx context.Context, q tableQuery, current Note, old document.Document) error {
		if err := access.current(ctx); err != nil {
			return err
		}
		fresh, err := getPublication(ctx, q, id, true)
		if err != nil {
			return err
		}
		row, err := articleRole(ctx, q, fresh, access.Actor, note, false, community.Edit)
		if err != nil {
			return err
		}
		if fresh.Owner != pub.Owner || fresh.Revision != pub.Revision || row.Revision != authorized.Revision {
			return communityMissing()
		}
		visible, err := visibleArticles(ctx, q, fresh, access.Actor, "")
		if err != nil {
			return err
		}
		visibleIDs = map[string]bool{}
		for _, item := range visible {
			visibleIDs[item.Note.ID] = true
		}
		lastRole, lastPermission = row.Role, row.Revision
		allowed := fileIDs(old)
		newFiles := fileIDs(candidate.Document)
		for _, asset := range newFiles {
			if slices.Contains(allowed, asset) {
				continue
			}
			var count int
			if err := q.QueryRowContext(ctx, "SELECT count(*) FROM thought_community_uploads WHERE note_id=? AND asset_id=? AND user_id=?", note, asset, access.Actor.UserID).Scan(&count); err != nil {
				return err
			}
			if count == 0 {
				return communityMissing()
			}
		}
		prior, _ := references(old)
		targets, _ := references(candidate.Document)
		introduced := []string{}
		for _, target := range targets {
			if !slices.Contains(prior, target) {
				introduced = append(introduced, target)
			}
		}
		for start := 0; start < len(introduced); start += 100 {
			resolved, err := communityResolveReferences(ctx, q, access, fresh, introduced[start:min(start+100, len(introduced))])
			if err != nil {
				return err
			}
			for _, target := range resolved {
				if !target.Available {
					return communityMissing()
				}
			}
		}
		return nil
	}
	change := s.noteWrite(ctx, scope, int64(body.Expected)+1, access.current)
	value, err := s.saveNote(ctx, change, candidate, author, false, guard)
	if err != nil {
		var public *fault.Error
		if errors.As(err, &public) && public.Code == "revision_conflict" && len(public.Current) > 0 {
			var current Note
			if json.Unmarshal(public.Current, &current) == nil {
				return result, fault.Revision(int64(body.Expected), current.Revision, project(current))
			}
		}
		return result, err
	}
	return CommunityNote{Note: project(value), Role: lastRole, Edit: lastRole.CanEdit(), Manage: lastRole.CanManage(), Permission: lastPermission}, nil
}
