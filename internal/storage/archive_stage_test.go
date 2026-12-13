package storage

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
)

func TestBackupStreamsThroughValidatedPrivateStagingWithExactOriginals(t *testing.T) {
	store, _, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	asset, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "staged", Filename: "original.txt", MIME: "text/plain", Data: []byte("Synthetic original bytes"), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateNote(ctx, "owner", "staged-note", noteBody(t, base.ID, base.Revision, map[string]any{"type": "doc", "content": []any{map[string]any{"type": "attachment", "attrs": map[string]any{"assetId": asset.ID}}}}), Author{}, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	staging := t.TempDir()
	backup, err := store.ExportBackup(ctx, "owner", "", staging)
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	info, err := backup.File.Stat()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(backup.File.Name())
	if err != nil {
		t.Fatal(err)
	}
	staged, err := stageBackupArchive(ctx, bytes.NewReader(raw), staging)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(raw)
	if staged.SourceSHA != hex.EncodeToString(hash[:]) || len(staged.Files) != 1 || len(staged.Payload.History) != 2 || info.Size() != int64(len(raw)) {
		t.Fatal("source identity or closure changed")
	}
	original, err := os.ReadFile(staged.Files[asset.ID].Path)
	if err != nil || string(original) != "Synthetic original bytes" {
		t.Fatal("staged original changed", err)
	}
	fileInfo, err := os.Stat(staged.Files[asset.ID].Path)
	if err != nil || fileInfo.Mode().Perm() != 0600 {
		t.Fatal("staged original permissions", err)
	}
	if filepath.Base(staged.Files[asset.ID].Path) != "original-0" {
		t.Fatal("archive path became extraction path")
	}
	root := staged.root
	if err := staged.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("staging not removed")
	}
}

func TestArchiveStagingFailsClosedBeforeBusinessWritesAndRemovesPartialFiles(t *testing.T) {
	store, _, _ := fixture(t)
	ctx := context.Background()
	knowledge(t, store)
	staging := t.TempDir()
	payload, _, err := store.backupSnapshot(ctx, "owner", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"missing-original", "directory-original", "manifest-original", "unsafe-unused", "duplicate-manifest", "corrupt-crc"} {
		t.Run(kind, func(t *testing.T) {
			value := payload
			value.Assets = []backupAsset{{ID: "file", Path: "assets/file", Filename: "original.txt", ContentType: "text/plain"}}
			if kind == "manifest-original" {
				value.Assets[0].Path = "manifest.json"
			}
			var buffer bytes.Buffer
			archive := zip.NewWriter(&buffer)
			raw, _ := json.Marshal(value)
			output, _ := archive.CreateHeader(&zip.FileHeader{Name: "manifest.json", Method: zip.Store})
			output.Write(raw)
			if kind != "missing-original" {
				name := "assets/file"
				if kind == "directory-original" {
					name += "/"
					value.Assets[0].Path = name
				}
				if kind == "directory-original" {
					// Keep the referenced name as the exact directory member.
					archive.Close()
					buffer.Reset()
					archive = zip.NewWriter(&buffer)
					raw, _ = json.Marshal(value)
					output, _ = archive.Create("manifest.json")
					output.Write(raw)
				}
				output, _ = archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
				if kind != "directory-original" {
					output.Write([]byte("Synthetic staged bytes"))
				}
			}
			if kind == "unsafe-unused" {
				output, _ = archive.Create("../outside")
				output.Write([]byte("x"))
			}
			if kind == "duplicate-manifest" {
				output, _ = archive.Create("manifest.json")
				output.Write(raw)
			}
			archive.Close()
			content := buffer.Bytes()
			if kind == "corrupt-crc" {
				index := bytes.Index(content, []byte("Synthetic staged bytes"))
				content[index] = 'X'
			}
			if _, err := stageBackupArchive(ctx, bytes.NewReader(content), staging); err == nil {
				t.Fatal("bad archive staged")
			}
			entries, err := os.ReadDir(staging)
			if err != nil || len(entries) != 0 {
				t.Fatal("partial archive retained", err)
			}
		})
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := stageBackupArchive(cancelled, bytes.NewReader(nil), staging); !errors.Is(err, context.Canceled) {
		t.Fatal("cancel not propagated", err)
	}
}
