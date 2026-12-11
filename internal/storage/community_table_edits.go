package storage

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

func communityTableAssets(ctx context.Context, q tableQuery, access CommunityAccess, note string, state multitable.Snapshot) (map[string]bool, error) {
	result := map[string]bool{}
	for _, id := range state.AssetIDs() {
		result[id] = true
	}
	rows, err := q.QueryContext(ctx, "SELECT asset_id FROM thought_community_uploads WHERE note_id=? AND user_id=?", note, access.Actor.UserID)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return result, err
		}
		result[id] = true
	}
	return result, rows.Err()
}
func communityTableVisible(ctx context.Context, q tableQuery, access CommunityAccess, grant communityTableGrant) (map[string]bool, error) {
	result := map[string]bool{}
	rows, err := visibleArticles(ctx, q, grant.Publication, access.Actor, "")
	if err != nil {
		return result, err
	}
	for _, row := range rows {
		result[row.Note.ID] = true
	}
	return result, nil
}
func (s *Store) ApplyCommunityTables(ctx context.Context, access CommunityAccess, id, note, parent, request string, batch multitable.Batch, author Author) (multitable.BatchOut, error) {
	result := multitable.BatchOut{}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return result, err
	}
	defer unlock()
	grant, err := communityTableAccess(ctx, s.db, access, id, note, parent, true)
	if err != nil {
		return result, err
	}
	decorate := func(out multitable.BatchOut) multitable.BatchOut {
		out.Structure.Role = string(grant.Article.Role)
		out.Structure.CanEdit = grant.Article.Role.CanEdit()
		out.Structure.CanManage = grant.Article.Role.CanManage()
		out.Structure.Publication = &grant.Publication.ID
		return out
	}
	hash, err := fingerprint(map[string]any{"publication_id": id, "parent_note_id": parent, "actor_id": access.Actor.UserID, "body": batch})
	if err != nil {
		return result, err
	}
	scope := operations.Scope{Owner: grant.Publication.Owner, Kind: "thought-community-table-edit", Resource: note, Request: request, Fingerprint: hash}
	if saved, found, err := replay[multitable.BatchOut](ctx, s.db, scope); found || err != nil {
		return decorate(saved), err
	}
	if grant.Article.Note.Revision != int64(batch.Expected) {
		err := tableConflict(ctx, s.db, grant.Article.Note, int64(batch.Expected))
		return result, communityTableConflict(err, decorate)
	}
	before, err := tableSnapshot(ctx, s.db, note)
	if err != nil {
		return result, err
	}
	assets, err := communityTableAssets(ctx, s.db, access, note, before)
	if err != nil {
		return result, err
	}
	visible, err := communityTableVisible(ctx, s.db, access, grant)
	if err != nil {
		return result, err
	}
	applied, err := before.Apply(batch, multitable.ApplyOptions{AllowedAssets: assets, AllowedNotes: visible})
	if err != nil {
		return result, err
	}
	guard := func(ctx context.Context, q tableQuery, current Note, prior, after multitable.Snapshot) error {
		if err := access.current(ctx); err != nil {
			return err
		}
		fresh, err := communityTableAccess(ctx, q, access, id, note, parent, true)
		if err != nil {
			return err
		}
		if fresh.Publication.ID != grant.Publication.ID || fresh.Publication.Owner != grant.Publication.Owner || fresh.Publication.Revision != grant.Publication.Revision || fresh.Article.Revision != grant.Article.Revision {
			return communityMissing()
		}
		allowed, err := communityTableAssets(ctx, q, access, note, prior)
		if err != nil {
			return err
		}
		for _, id := range after.AssetIDs() {
			if !allowed[id] {
				return communityMissing()
			}
		}
		allowedNotes, err := communityTableVisible(ctx, q, access, fresh)
		if err != nil {
			return err
		}
		old := prior.NoteIDs()
		for _, id := range after.NoteIDs() {
			if !slices.Contains(old, id) && !allowedNotes[id] {
				return communityMissing()
			}
		}
		return nil
	}
	lookup := func(ctx context.Context, ids []string) (map[string]string, error) {
		profiles, err := access.profiles(ctx, ids, nil)
		if err != nil {
			return nil, err
		}
		result := map[string]string{}
		for _, profile := range profiles {
			if profile.Active && slices.Contains(ids, profile.ID) {
				name := profile.DisplayName
				if name == "" {
					name = profile.Username
				}
				result[profile.ID] = name
			}
		}
		return result, nil
	}
	result, err = s.commitTablesGuarded(ctx, scope, grant.Article.Note, before, applied.State, applied.Changed, author, lookup, false, guard)
	return decorate(result), communityTableConflict(err, decorate)
}
func communityTableConflict(err error, decorate func(multitable.BatchOut) multitable.BatchOut) error {
	if err == nil {
		return nil
	}
	var public *fault.Error
	if errors.As(err, &public) && public.Code == "revision_conflict" && len(public.Current) > 0 && public.ExpectedRevision != nil && public.CurrentRevision != nil {
		var current multitable.BatchOut
		if json.Unmarshal(public.Current, &current) == nil && current.Structure.NoteID != "" {
			return fault.Revision(*public.ExpectedRevision, *public.CurrentRevision, decorate(current))
		}
	}
	return err
}
