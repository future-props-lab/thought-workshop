package storage

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

const backupMaximumBytes int64 = 8 << 30

// Backup is a complete, private ZIP. Close removes its response-scoped files;
// callers must not expose a partially written archive to the client.
type Backup struct {
	File *os.File
	root string
	once sync.Once
	err  error
}

func (b *Backup) Close() error {
	b.once.Do(func() {
		b.err = b.File.Close()
		if err := os.RemoveAll(b.root); b.err == nil {
			b.err = err
		}
	})
	return b.err
}

type backupReader struct {
	context.Context
	io.Reader
}

func (r backupReader) Read(p []byte) (int, error) {
	if err := r.Context.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

type backupManifestWriter struct{ bytes.Buffer }

func (w *backupManifestWriter) Write(p []byte) (int, error) {
	if len(p) > backupManifestLimit-w.Len() {
		return 0, fault.New(413, "backup_capacity", "备份清单超过大小限制")
	}
	return w.Buffer.Write(p)
}

// ExportBackup creates the version-9 portable business backup. Account
// preferences and publication grants are intentionally outside this format;
// the full installation migration preserves those separately.
func (s *Store) ExportBackup(ctx context.Context, owner, knowledge, staging string) (_ *Backup, resultErr error) {
	if staging == "" || !filepath.IsAbs(staging) {
		return nil, fault.New(503, "backup_unavailable", "备份暂存目录尚未配置")
	}
	if s.Assets == nil {
		return nil, fault.New(503, "asset_metadata_unavailable", "素材目录尚未连接")
	}
	select {
	case s.backups <- struct{}{}:
		defer func() { <-s.backups }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	payload, ids, err := s.backupSnapshot(ctx, owner, knowledge)
	if err != nil {
		return nil, err
	}
	if len(ids)+1 > 10000 {
		return nil, fault.New(413, "backup_capacity", "文件数量超过备份限制")
	}
	entries := make(map[string]assets.Asset, len(ids))
	total := int64(0)
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\\x00") {
			return nil, fault.New(422, "invalid_asset_id", "备份文件标识无效")
		}
		row, err := s.libraryAsset(ctx, owner, id)
		if err != nil {
			return nil, err
		}
		if row.ByteSize < 0 || row.ByteSize > 200<<20 || row.ByteSize > backupMaximumBytes-total {
			return nil, fault.New(413, "backup_capacity", "备份超过大小限制")
		}
		total += row.ByteSize
		entries[id] = row
		payload.Assets = append(payload.Assets, backupAsset{ID: id, Path: "assets/" + id, Filename: row.OriginalFilename, ContentType: row.MIMEType})
	}
	var manifest backupManifestWriter
	encoder := json.NewEncoder(&manifest)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return nil, err
	}
	if int64(manifest.Len()) > backupMaximumBytes-total {
		return nil, fault.New(413, "backup_capacity", "备份超过大小限制")
	}
	root, err := os.MkdirTemp(staging, "thought-backup-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			os.RemoveAll(root)
		}
	}()
	file, err := os.OpenFile(filepath.Join(root, "thought-workshop.zip"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			file.Close()
		}
	}()
	archive := zip.NewWriter(file)
	write, err := archive.CreateHeader(&zip.FileHeader{Name: "manifest.json", Method: zip.Deflate})
	if err != nil {
		return nil, err
	}
	if _, err = write.Write(manifest.Bytes()); err != nil {
		return nil, err
	}
	for _, entry := range payload.Assets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		original := entries[entry.ID]
		source, current, err := s.Assets.Content(ctx, owner, entry.ID)
		if err != nil {
			return nil, err
		}
		if original.ID != current.ID || original.Revision != current.Revision || original.ByteSize != current.ByteSize || original.OriginalFilename != current.OriginalFilename || original.MIMEType != current.MIMEType {
			source.Close()
			return nil, fault.New(409, "asset_revision_conflict", "备份文件在准备后已变化")
		}
		write, err = archive.CreateHeader(&zip.FileHeader{Name: entry.Path, Method: zip.Deflate})
		if err == nil {
			var copied int64
			copied, err = io.Copy(write, backupReader{Context: ctx, Reader: io.LimitReader(source, current.ByteSize+1)})
			if err == nil && copied != current.ByteSize {
				err = fault.New(409, "asset_integrity", "备份文件大小在读取期间已变化")
			}
		}
		closeErr := source.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	if err := file.Sync(); err != nil {
		return nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return &Backup{File: file, root: root}, nil
}
