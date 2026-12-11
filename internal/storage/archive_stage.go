package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/zipguard"
)

type stagedThoughtFile struct {
	Path  string
	Bytes int64
	SHA   string
}
type stagedThoughtArchive struct {
	Payload   backupPayload
	Files     map[string]stagedThoughtFile
	SourceSHA string
	root      string
}

func (a *stagedThoughtArchive) Close() error { return os.RemoveAll(a.root) }

// stageBackupArchive streams the upload and referenced originals into private,
// generated filenames. Archive-supplied paths are lookup keys only. Validation
// completes before it returns anything that can enter a business transaction.
func stageBackupArchive(ctx context.Context, upload io.Reader, staging string) (_ *stagedThoughtArchive, resultErr error) {
	if staging == "" || !filepath.IsAbs(staging) {
		return nil, fault.New(503, "archive_unavailable", "归档暂存目录尚未配置")
	}
	info, err := os.Lstat(staging)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, fault.New(503, "archive_unavailable", "归档暂存目录不可用")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp(staging, "thought-import-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			os.RemoveAll(root)
		}
	}()
	file, err := os.OpenFile(filepath.Join(root, "upload.zip"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	hash := sha256.New()
	count, err := io.Copy(io.MultiWriter(file, hash), backupReader{Context: ctx, Reader: io.LimitReader(upload, backupMaximumBytes+1)})
	if err != nil {
		return nil, err
	}
	if count > backupMaximumBytes {
		return nil, fault.New(413, "archive_capacity", "备份超过大小限制")
	}
	files, err := zipguard.Open(file, count, zipguard.Limits{Entries: 10000, ArchiveBytes: backupMaximumBytes, ExpandedBytes: backupMaximumBytes})
	if err != nil {
		return nil, err
	}
	var manifest bytes.Buffer
	if err := zipguard.Copy(ctx, files["manifest.json"], &manifest, backupManifestLimit); err != nil {
		return nil, err
	}
	payload, err := parseBackupManifest(manifest.Bytes())
	if err != nil {
		return nil, err
	}
	result := &stagedThoughtArchive{Payload: payload, Files: map[string]stagedThoughtFile{}, SourceSHA: hex.EncodeToString(hash.Sum(nil)), root: root}
	// Check the complete file inventory before creating the first staged body.
	for _, asset := range payload.Assets {
		member := files[asset.Path]
		if asset.Path == "manifest.json" || member == nil || member.Mode().IsDir() {
			return nil, invalidBackup()
		}
		if member.UncompressedSize64 > 200<<20 {
			return nil, fault.New(413, "archive_capacity", "文件超过大小限制")
		}
	}
	for i, asset := range payload.Assets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		path := filepath.Join(root, "original-"+strconv.Itoa(i))
		target, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		hash := sha256.New()
		err = zipguard.Copy(ctx, files[asset.Path], io.MultiWriter(target, hash), 200<<20)
		if err == nil {
			err = target.Sync()
		}
		closeErr := target.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		result.Files[asset.ID] = stagedThoughtFile{Path: path, Bytes: int64(files[asset.Path].UncompressedSize64), SHA: hex.EncodeToString(hash.Sum(nil))}
	}
	return result, nil
}
