package storage

import (
	"context"
	"database/sql"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/community"
)

func (s *Store) CommunitySettings(ctx context.Context, access CommunityAccess, id string, notes []string) ([]community.ArticleConfig, error) {
	result := []community.ArticleConfig{}
	if len(notes) < 1 || len(notes) > 2000 {
		return result, fault.New(422, "validation_error", "文章查询范围无效")
	}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	pub, err := getPublication(ctx, tx, id, true)
	if err != nil {
		return result, err
	}
	seen := map[string]bool{}
	for _, note := range notes {
		if seen[note] {
			continue
		}
		seen[note] = true
		row, err := articleRole(ctx, tx, pub, access.Actor, note, true, community.Manage)
		if err != nil {
			return result, err
		}
		value, err := articleConfig(ctx, tx, access, pub, row)
		if err != nil {
			return result, err
		}
		result = append(result, value)
	}
	return result, tx.Commit()
}
func (s *Store) CommunityPermissions(ctx context.Context, access CommunityAccess, id, request string, body community.PermissionInput) ([]community.ArticleConfig, error) {
	result := []community.ArticleConfig{}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return result, err
	}
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()
	pub, err := getPublication(ctx, s.db, id, true)
	if err != nil {
		return result, err
	}
	for _, setting := range body.Articles {
		if _, err := articleRole(ctx, s.db, pub, access.Actor, setting.Note, true, community.Manage); err != nil {
			return result, err
		}
	}
	names, err := community.MemberNames(body.Articles)
	if err != nil {
		return result, err
	}
	profileIDs, err := publicationDirectoryIDs(ctx, s.db, id, pub.Publisher)
	if err != nil {
		return result, err
	}
	unlock()
	unlock = nil
	cached, err := snapshotDirectory(ctx, access, profileIDs, names)
	if err != nil {
		return result, err
	}
	members, err := resolveCommunityMembers(ctx, cached, body.Articles)
	if err != nil {
		return result, err
	}
	var permit communityPermit
	unlock, permit, err = s.lockCommunityFresh(ctx, access)
	if err != nil {
		return result, err
	}
	hash, err := fingerprint(map[string]any{"body": body, "actor": access.Actor.UserID})
	if err != nil {
		return result, err
	}
	scope := operations.Scope{Owner: pub.Owner, Kind: "thought-publication-permissions", Resource: id, Request: request, Fingerprint: hash}
	beforeWrite := func(ctx context.Context) error {
		unlock()
		unlock = nil
		unlock, permit, err = s.lockCommunityFresh(ctx, access)
		return err
	}
	return performBeforeWrite(ctx, s, scope, nil, beforeWrite, func(tx *sql.Tx) ([]community.ArticleConfig, error) {
		if err := permit.valid(ctx); err != nil {
			return result, err
		}
		current, err := getPublication(ctx, tx, id, true)
		if err != nil {
			return result, err
		}
		for _, setting := range body.Articles {
			if _, err := articleRole(ctx, tx, current, access.Actor, setting.Note, true, community.Manage); err != nil {
				return result, err
			}
		}
		for _, setting := range body.Articles {
			if err := applyCommunitySettings(ctx, tx, current, setting, members[setting.Note], false); err != nil {
				return result, err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE thought_publications SET updated_at=? WHERE id=?", now(), id); err != nil {
			return result, err
		}
		for _, setting := range body.Articles {
			note, _, err := loadNote(ctx, tx, pub.Owner, setting.Note)
			if err != nil {
				return result, err
			}
			row := publishedRow{Note: note, Revision: int64(setting.Expected) + 1, Visibility: setting.Visibility, Active: setting.Active}
			value, err := articleConfig(ctx, tx, cached, current, row)
			if err != nil {
				return result, err
			}
			result = append(result, value)
		}
		return result, nil
	}, false)
}
