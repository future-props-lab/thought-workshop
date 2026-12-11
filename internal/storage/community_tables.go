package storage

import (
	"context"
	"database/sql"
	"slices"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"github.com/future-props-lab/thought-workshop/internal/community"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

type communityTableGrant struct {
	Publication publicationRow
	Article     publishedRow
}

func communityTableAccess(ctx context.Context, q query, access CommunityAccess, id, note, parent string, writing bool) (communityTableGrant, error) {
	result := communityTableGrant{}
	pub, err := getPublication(ctx, q, id, true)
	if err != nil {
		return result, err
	}
	if parent != "" {
		row, err := articleRole(ctx, q, pub, access.Actor, parent, false, community.Read)
		if err != nil {
			return result, err
		}
		doc, err := document.Normalize(row.Note.Document)
		if err != nil {
			return result, err
		}
		refs, _ := references(doc)
		if !slices.Contains(refs, note) {
			return result, communityMissing()
		}
		var target string
		if err := q.QueryRowContext(ctx, "SELECT p.id FROM thought_publications p JOIN thought_notes n ON n.knowledge_base_id=p.knowledge_base_id AND n.owner_user_id=p.owner_user_id WHERE n.id=? AND n.owner_user_id=? AND p.active=1", note, pub.Owner).Scan(&target); err != nil {
			if err == sql.ErrNoRows {
				return result, communityMissing()
			}
			return result, err
		}
		pub, err = getPublication(ctx, q, target, true)
		if err != nil {
			return result, err
		}
	}
	level := community.Read
	if writing {
		level = community.Edit
	}
	row, err := articleRole(ctx, q, pub, access.Actor, note, false, level)
	if err != nil {
		return result, err
	}
	if row.Note.Kind != "multitable" {
		return result, communityMissing()
	}
	return communityTableGrant{Publication: pub, Article: row}, nil
}
func grantStructure(grant communityTableGrant, state multitable.Snapshot) multitable.Structure {
	result := structure(grant.Article.Note, state)
	result.Role = string(grant.Article.Role)
	result.CanEdit = grant.Article.Role.CanEdit()
	result.CanManage = grant.Article.Role.CanManage()
	result.Publication = &grant.Publication.ID
	return result
}
func (s *Store) CommunityTableStructure(ctx context.Context, access CommunityAccess, id, note, parent string) (multitable.Structure, error) {
	if err := access.current(ctx); err != nil {
		return multitable.Structure{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return multitable.Structure{}, err
	}
	defer tx.Rollback()
	grant, err := communityTableAccess(ctx, tx, access, id, note, parent, false)
	if err != nil {
		return multitable.Structure{}, err
	}
	state, err := tableSnapshot(ctx, tx, note)
	if err != nil {
		return multitable.Structure{}, err
	}
	return grantStructure(grant, state), tx.Commit()
}
func (s *Store) CommunityTableRecords(ctx context.Context, access CommunityAccess, id, note, tableID, parent string, query multitable.Query) (multitable.RecordPage, error) {
	result := multitable.RecordPage{}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	grant, err := communityTableAccess(ctx, tx, access, id, note, parent, false)
	if err != nil {
		return result, err
	}
	state, err := tableSnapshot(ctx, tx, note)
	if err != nil {
		return result, err
	}
	table, found := state.Table(tableID)
	if !found {
		return result, communityMissing()
	}
	result, err = queryTableRecords(ctx, tx, table, query, grant.Article.Note.Revision)
	if err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	visible := multitable.Snapshot{Tables: []multitable.Table{table}, Records: map[string][]multitable.Record{table.ID: result.Items}}
	visible.Tables[0].Fields = slices.Clone(table.Fields)
	for i := range visible.Tables[0].Fields {
		visible.Tables[0].Fields[i].Config.Defaults = nil
	}
	ids := visible.PeopleIDs()
	profiles, err := access.profiles(ctx, ids, nil)
	if err != nil {
		return result, err
	}
	result.People = map[string]string{}
	for _, profile := range profiles {
		if profile.Active && slices.Contains(ids, profile.ID) {
			name := textutil.Trim(profile.DisplayName)
			if name == "" {
				name = profile.Username
			}
			result.People[profile.ID] = name
		}
	}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	verify, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer verify.Rollback()
	current, err := communityTableAccess(ctx, verify, access, id, note, parent, false)
	if err != nil {
		return result, err
	}
	if current.Publication.ID != grant.Publication.ID || current.Publication.Revision != grant.Publication.Revision || current.Article.Revision != grant.Article.Revision || current.Article.Note.Revision != grant.Article.Note.Revision {
		return multitable.RecordPage{}, communityMissing()
	}
	return result, verify.Commit()
}
func (s *Store) CommunityTableConversion(ctx context.Context, access CommunityAccess, id, note, parent string, table multitable.Table) (TableConversion, error) {
	if err := access.current(ctx); err != nil {
		return TableConversion{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return TableConversion{}, err
	}
	defer tx.Rollback()
	if _, err := communityTableAccess(ctx, tx, access, id, note, parent, true); err != nil {
		return TableConversion{}, err
	}
	state, err := tableSnapshot(ctx, tx, note)
	if err != nil {
		return TableConversion{}, err
	}
	result, err := convertTableSnapshot(state, table)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
