package storage

import (
	"context"
	"database/sql"
	"os"
	"slices"

	"github.com/future-props-lab/fpl-core/apphost/assets"
	"github.com/future-props-lab/thought-workshop/internal/community"
	"github.com/future-props-lab/thought-workshop/internal/document"
)

type communityAssetProof struct {
	Owner, Publication, Asset, Note                    string
	PublicationRevision, NoteRevision, ArticleRevision int64
	Cover                                              bool
}

func articleFileIDs(ctx context.Context, q query, row publishedRow) ([]string, error) {
	// The note has already passed article authorization. Only current content is
	// public; retained history and other source-owner files are not a grant.
	doc, err := document.Normalize(row.Note.Document)
	if err != nil {
		return nil, err
	}
	ids := fileIDs(doc)
	if row.Note.Kind == "multitable" {
		state, err := tableSnapshot(ctx, q, row.Note.ID)
		if err != nil {
			return nil, err
		}
		for _, id := range state.AssetIDs() {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}
func communityAssetAuthorization(ctx context.Context, q tableQuery, access CommunityAccess, id, asset, note string, cover bool) (communityAssetProof, error) {
	proof := communityAssetProof{}
	pub, err := getPublication(ctx, q, id, true)
	if err != nil {
		return proof, err
	}
	proof = communityAssetProof{Owner: pub.Owner, Publication: pub.ID, PublicationRevision: pub.Revision, Asset: asset, Cover: cover}
	if cover {
		if note != "" || pub.Cover == nil || (asset != "" && asset != *pub.Cover) {
			return proof, communityMissing()
		}
		visible, err := visibleArticles(ctx, q, pub, access.Actor, "")
		if err != nil {
			return proof, err
		}
		if len(visible) == 0 && !access.Actor.Owns(pub.Owner) {
			return proof, communityMissing()
		}
		proof.Asset = *pub.Cover
		return proof, nil
	}
	if asset == "" {
		return proof, communityMissing()
	}
	var rows []publishedRow
	if note != "" {
		row, err := articleRole(ctx, q, pub, access.Actor, note, false, community.Read)
		if err != nil {
			return proof, err
		}
		rows = []publishedRow{row}
	} else {
		rows, err = visibleArticles(ctx, q, pub, access.Actor, "")
		if err != nil {
			return proof, err
		}
	}
	for _, row := range rows {
		ids, err := articleFileIDs(ctx, q, row)
		if err != nil {
			return proof, err
		}
		allowed := slices.Contains(ids, asset)
		if !allowed && note != "" && row.Role.CanEdit() {
			var count int
			if err := q.QueryRowContext(ctx, "SELECT count(*) FROM thought_community_uploads WHERE note_id=? AND asset_id=? AND user_id=?", note, asset, access.Actor.UserID).Scan(&count); err != nil {
				return proof, err
			}
			allowed = count > 0
		}
		if allowed {
			proof.Note = row.Note.ID
			proof.NoteRevision = row.Note.Revision
			proof.ArticleRevision = row.Revision
			return proof, nil
		}
	}
	return proof, communityMissing()
}
func (s *Store) OpenCommunityFile(ctx context.Context, access CommunityAccess, publication, asset, note string, cover bool) (*os.File, assets.Asset, error) {
	if err := access.current(ctx); err != nil {
		return nil, assets.Asset{}, err
	}
	snapshot := func() (communityAssetProof, error) {
		tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return communityAssetProof{}, err
		}
		defer tx.Rollback()
		proof, err := communityAssetAuthorization(ctx, tx, access, publication, asset, note, cover)
		if err != nil {
			return proof, err
		}
		return proof, tx.Commit()
	}
	proof, err := snapshot()
	if err != nil {
		return nil, assets.Asset{}, err
	}
	if err := access.current(ctx); err != nil {
		return nil, assets.Asset{}, err
	}
	current, err := snapshot()
	if err != nil {
		return nil, assets.Asset{}, err
	}
	if proof != current {
		return nil, assets.Asset{}, communityMissing()
	}
	if _, err := s.libraryAsset(ctx, current.Owner, current.Asset); err != nil {
		return nil, assets.Asset{}, err
	}
	return s.Assets.Content(ctx, current.Owner, current.Asset)
}
