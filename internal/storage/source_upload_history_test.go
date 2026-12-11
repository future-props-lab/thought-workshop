package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/maintenance/originals"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFrozenUnknownUploadCanRemainDurableAcrossExitWithoutConfirmingOrReplaying(t *testing.T) {
	ctx := context.Background()
	store, db, _ := fixture(t)
	base, _ := filepath.EvalSymlinks(t.TempDir())
	snapshot := filepath.Join(base, "source")
	sourceRoot := filepath.Join(snapshot, "thought")
	os.MkdirAll(filepath.Join(sourceRoot, "upload-staging/owner"), 0700)
	target := filepath.Join(base, "target")
	os.Mkdir(target, 0700)
	body := []byte("Synthetic staged original bytes")
	digest := sha256.Sum256(body)
	description, _ := json.Marshal(sourceUploadDescription{Kind: "attachment", Filename: "pending.txt", MIME: "text/plain", Bytes: int64(len(body)), SHA256: hex.EncodeToString(digest[:])})
	args := []any{"owner", "source-pending", strings.Repeat("b", 64), string(description), "staged", nil, "2026-12-01 12:13:14", "2026-12-01 12:13:14"}
	// The explicit columns below deliberately retain the legacy NULL and row state.
	insert := `INSERT INTO thought_upload_intents(owner_user_id,request_id,descriptor_sha256,descriptor,state,result,created_at,updated_at)VALUES(?,?,?,?,?,?,?,?)`
	if _, e := db.Exec(insert, args...); e != nil {
		t.Fatal(e)
	}
	sourceDB, e := sqlite.Create(ctx, filepath.Join(sourceRoot, "service.db"))
	if e != nil {
		t.Fatal(e)
	}
	sourceDB.Exec(`CREATE TABLE thought_upload_intents(owner_user_id TEXT,request_id TEXT,descriptor_sha256 TEXT,descriptor TEXT,state TEXT,result TEXT,created_at TEXT,updated_at TEXT)`)
	if _, e = sourceDB.Exec(insert, args...); e != nil {
		t.Fatal(e)
	}
	sourceDB.Close()
	os.WriteFile(filepath.Join(sourceRoot, "upload-staging/owner/source-pending.upload"), body, 0400)
	entries := map[string]sourcebusiness.ManifestEntry{}
	filepath.WalkDir(snapshot, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(path)
		s := sha256.Sum256(b)
		rel, _ := filepath.Rel(snapshot, path)
		os.Chmod(path, 0400)
		entries[filepath.ToSlash(rel)] = sourcebusiness.ManifestEntry{Bytes: int64(len(b)), SHA256: hex.EncodeToString(s[:]), Mode: 0400}
		return nil
	})
	raw, _ := json.Marshal(sourcebusiness.Manifest{Files: entries, Symlinks: map[string]string{}})
	manifest := filepath.Join(base, "manifest.json")
	os.WriteFile(manifest, raw, 0600)
	digest = sha256.Sum256(raw)
	manifestSHA := hex.EncodeToString(digest[:])
	revision := strings.Repeat("a", 40)
	filepath.WalkDir(snapshot, func(path string, d os.DirEntry, e error) error {
		if e == nil && d.IsDir() {
			os.Chmod(path, 0500)
		}
		return e
	})
	t.Cleanup(func() {
		filepath.WalkDir(snapshot, func(path string, d os.DirEntry, e error) error {
			if e == nil && d.IsDir() {
				os.Chmod(path, 0700)
			}
			return nil
		})
	})
	tree, e := sourcebusiness.PreserveTree(ctx, sourcebusiness.TreeContract{Provider: "dsh-thought-workshop-history", SourceRevision: revision, RootRelative: "thought", MaximumFiles: 3, MaximumBytes: 1 << 20, MaximumFileBytes: 1 << 20}, sourcebusiness.TreeRequest{SnapshotRoot: snapshot, Manifest: sourcebusiness.FileEvidence{Path: manifest, Bytes: int64(len(raw)), SHA256: manifestSHA}, Destination: filepath.Join(target, "source-history")})
	if e != nil {
		t.Fatal(e)
	}
	p := publication.Provider{Version: 1, State: "verified_stopped", Application: "dsh-thought-workshop", AccountID: "owner", Source: originals.Source{Revision: revision, ManifestSHA256: manifestSHA}, Sidefiles: tree}
	h, e := OpenSourceUploadHistory(ctx, target, p)
	if e != nil {
		t.Fatal(e)
	}
	store.SourceUploads = h
	blockers, e := store.uploadLifecycleBlockers(ctx)
	if e != nil || len(blockers) != 0 {
		t.Fatal(blockers, e)
	}
	summary, e := store.SourceRecovery(ctx, "owner")
	if e != nil || summary.PendingUploads != 1 || summary.PreservedUnknown != 1 || summary.Replayed {
		t.Fatal(summary, e)
	}
	var state string
	var result any
	if e = db.QueryRow(`SELECT state,result FROM thought_upload_intents WHERE request_id='source-pending'`).Scan(&state, &result); e != nil || state != "staged" || result != nil {
		t.Fatal("fabricated upload settlement", state, result, e)
	}
	if _, e = db.Exec(`UPDATE thought_upload_intents SET descriptor_sha256=? WHERE request_id='source-pending'`, strings.Repeat("c", 64)); e != nil {
		t.Fatal(e)
	}
	blockers, e = store.uploadLifecycleBlockers(ctx)
	if e != nil || len(blockers) != 1 {
		t.Fatal("changed row detached", blockers, e)
	}
	db.Exec(`UPDATE thought_upload_intents SET descriptor_sha256=? WHERE request_id='source-pending'`, strings.Repeat("b", 64))
	file := filepath.Join(target, "source-history/files/upload-staging/owner/source-pending.upload")
	os.Chmod(file, 0600)
	os.WriteFile(file, []byte("changed"), 0600)
	if _, e = store.uploadLifecycleBlockers(ctx); e == nil {
		t.Fatal("lost staged bytes allowed stop")
	}
}
