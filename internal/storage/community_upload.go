package storage

import (
	"context"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/community"
)

// UploadCommunityAttachment stores an article attachment in the publication
// owner's library and records the editor's grant for the target note. Content
// authorization re-reads that grant when a saved document references it.
func (s *Store) UploadCommunityAttachment(ctx context.Context, access CommunityAccess, publication, note, request, filename, mime string, data []byte, maximum int64) (assets.File, error) {
	result := assets.File{}
	if err := access.current(ctx); err != nil {
		return result, err
	}
	if s.Assets == nil {
		return result, fault.New(503, "thought_upload_unavailable", "上传组件尚未连接")
	}
	pub, err := getPublication(ctx, s.db, publication, true)
	if err != nil {
		return result, err
	}
	if _, err := articleRole(ctx, s.db, pub, access.Actor, note, false, community.Edit); err != nil {
		return result, err
	}
	result, err = s.Assets.UploadLibrary(ctx, pub.Owner, assets.Upload{RequestID: request, Filename: filename, MIME: mime, Data: data, MaxBytes: maximum})
	if err != nil {
		return result, err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO thought_community_uploads(note_id,asset_id,user_id) VALUES(?,?,?)`, note, result.ID, access.Actor.UserID); err != nil {
		return result, err
	}
	return result, nil
}
