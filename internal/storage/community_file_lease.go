package storage

import (
	"context"
	"database/sql"
	"fmt"
	"os"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/mediarender"
)

// CommunityFileLease retains the exact original publication/article evidence;
// it cannot choose another article or become a generic source-owner file grant.
// The FD is borrowed. The HTTP owner closes it after sending/derivation.
type CommunityFileLease struct {
	store      *Store
	access     CommunityAccess
	proof      communityAssetProof
	asset      assets.Asset
	file       *os.File
	version    os.FileInfo
	allowDraft bool
}

func (*CommunityFileLease) MarshalJSON() ([]byte, error) {
	return nil, fmt.Errorf("社区文件授权范围不能序列化")
}
func (s *Store) communityFileSnapshot(ctx context.Context, access CommunityAccess, publication, asset, note string, cover, allowDraft bool) (communityAssetProof, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return communityAssetProof{}, err
	}
	defer tx.Rollback()
	proof, err := communityAssetAuthorizationScope(ctx, tx, access, publication, asset, note, cover, allowDraft)
	if err != nil {
		return proof, err
	}
	return proof, ctx.Err()
}

// OpenCommunityFileLease selects one original evidence scope and immediately
// revalidates it. All source SQL transactions end before file or renderer IO.
func (s *Store) OpenCommunityFileLease(ctx context.Context, access CommunityAccess, publication, asset, note string, cover bool) (*os.File, assets.Asset, *CommunityFileLease, error) {
	if err := access.current(ctx); err != nil {
		return nil, assets.Asset{}, nil, err
	}
	proof, err := s.communityFileSnapshot(ctx, access, publication, asset, note, cover, note != "")
	if err != nil {
		return nil, assets.Asset{}, nil, err
	}
	if _, err := s.libraryAsset(ctx, proof.Owner, proof.Asset); err != nil {
		return nil, assets.Asset{}, nil, err
	}
	file, metadata, err := s.Assets.Content(ctx, proof.Owner, proof.Asset)
	if err != nil {
		return nil, assets.Asset{}, nil, err
	}
	version, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, assets.Asset{}, nil, err
	}
	lease := &CommunityFileLease{store: s, access: access, proof: proof, asset: metadata, file: file, version: version, allowDraft: note != ""}
	if err := lease.Revalidate(ctx); err != nil {
		file.Close()
		return nil, assets.Asset{}, nil, err
	}
	return file, metadata, lease, nil
}
func (l *CommunityFileLease) currentScope(ctx context.Context) error {
	// A missing note_id originally selected a specific visible article. Future
	// checks use exactly that note, but retain the original allow-draft flag.
	proof, err := l.store.communityFileSnapshot(ctx, l.access, l.proof.Publication, l.proof.Asset, l.proof.Note, l.proof.Cover, l.allowDraft)
	if err != nil {
		return err
	}
	if proof != l.proof {
		return communityMissing()
	}
	return nil
}
func (l *CommunityFileLease) currentOriginal(ctx context.Context) error {
	descriptor, err := l.store.libraryAsset(ctx, l.proof.Owner, l.proof.Asset)
	if err != nil {
		return err
	}
	current, metadata, err := l.store.Assets.Content(ctx, l.proof.Owner, l.proof.Asset)
	if err != nil {
		return err
	}
	defer current.Close()
	held, err := l.file.Stat()
	if err != nil {
		return err
	}
	now, err := current.Stat()
	if err != nil {
		return err
	}
	if descriptor != l.asset || metadata != l.asset || !mediarender.SameOriginalVersion(l.version, held) || !mediarender.SameOriginalVersion(l.version, now) {
		return communityMissing()
	}
	return nil
}

// Revalidate repeats the original viewer, publication/article and metadata/FD
// selection before returning bytes, including on cache/HEAD/conditional hits.
// It holds no Store-wide lock and never calls a renderer under a SQL transaction.
func (l *CommunityFileLease) Revalidate(ctx context.Context) error {
	if l == nil || l.store == nil || l.file == nil {
		return communityMissing()
	}
	if err := l.access.current(ctx); err != nil {
		return err
	}
	if err := l.currentScope(ctx); err != nil {
		return err
	}
	if err := l.currentOriginal(ctx); err != nil {
		return err
	}
	if err := l.access.current(ctx); err != nil {
		return err
	}
	if err := l.currentScope(ctx); err != nil {
		return err
	}
	if err := l.currentOriginal(ctx); err != nil {
		return err
	}
	return ctx.Err()
}
