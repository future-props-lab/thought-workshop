package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/knowledgetools"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
	"github.com/google/uuid"
)

func portableImportFixture(t *testing.T) []byte {
	t.Helper()
	store, _, _ := fixture(t)
	ctx := context.Background()
	note, table := tableFixture(t, store)
	asset, err := store.Assets.UploadLibrary(ctx, "owner", assets.Upload{RequestID: "portable-original", Filename: "original.txt", MIME: "text/plain", Data: []byte("Synthetic portable original"), MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	table.Fields = append(table.Fields, multitable.Field{ID: "removed-original", Name: "Original", Type: "attachment", Position: 4, Options: []multitable.Option{}})
	record := multitable.Record{ID: "portable-row", Values: map[string]any{table.Fields[0].ID: "Archived data", "removed-original": []string{asset.ID}}}
	if _, err := store.ApplyTables(ctx, "owner", note.ID, "portable-record", tableBatch(t, 0, multitable.Operation{Op: "table.put", Table: &table}, multitable.Operation{Op: "records.put", TableID: table.ID, Records: []multitable.Record{record}}), Author{ID: "old-table-author"}, nil); err != nil {
		t.Fatal(err)
	}
	table.Fields = table.Fields[:4]
	if _, err := store.ApplyTables(ctx, "owner", note.ID, "portable-remove-field", tableBatch(t, 1, multitable.Operation{Op: "table.put", Table: &table}), Author{ID: "old-table-author"}, nil); err != nil {
		t.Fatal(err)
	}
	base, err := store.GetKnowledge(ctx, "owner", note.KnowledgeID)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := store.CreateNote(ctx, "owner", "portable-plain", noteBody(t, base.ID, base.Revision, map[string]any{"type": "doc", "content": []any{map[string]any{"type": "attachment", "attrs": map[string]any{"assetId": asset.ID}}}}), Author{ID: "old-account", Name: "Preserved name"}, context.Context.Err)
	if err != nil {
		t.Fatal(err)
	}
	history, err := store.History(ctx, "owner", plain.ID, nil, 30)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateCheckpoint(ctx, "owner", plain.ID, "portable-checkpoint", knowledgetools.CheckpointInput{Name: "Original snapshot", History: history.Items[0].ID}); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"name": "Reusable original", "document": json.RawMessage(plain.Document)})
	template, err := knowledgetools.DecodeTemplate(raw, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveTemplate(ctx, "owner", "", "portable-template", template); err != nil {
		t.Fatal(err)
	}
	base, err = store.GetKnowledge(ctx, "owner", base.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.TransitionKnowledge(ctx, "owner", base.ID, "portable-trash", base.Revision, false, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	backup, err := store.ExportBackup(ctx, "owner", "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	content, err := os.ReadFile(backup.File.Name())
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func TestPortableImportRestoresWholeClosureWithIndependentIDsAndImmutableReceipt(t *testing.T) {
	content := portableImportFixture(t)
	store, db, files := fixture(t)
	ctx := context.Background()
	staging := t.TempDir()
	authorized := 0
	options := ImportOptions{Staging: staging, Author: Author{ID: "new-account", Name: "New editor"}, Authorize: func() error { authorized++; return nil }}
	result, err := store.ImportBackup(ctx, "destination", "portable-once", bytes.NewReader(content), options)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Knowledge) != 1 || len(result.Notes) != 2 || len(result.Warnings) != 0 || authorized != 4 {
		t.Fatal("unexpected import closure or authorization", result, authorized)
	}
	if rows(t, db, "SELECT count(*) FROM thought_notes") != 3 || rows(t, db, "SELECT count(*) FROM thought_note_history") != 6 || rows(t, db, "SELECT count(*) FROM thought_templates") != 1 || rows(t, db, "SELECT count(*) FROM thought_checkpoints") != 1 || rows(t, files, "SELECT count(*) FROM visual_assets") != 1 {
		t.Fatal("restored closure incomplete")
	}
	if rows(t, db, "SELECT count(*) FROM thought_note_history WHERE source!='import' AND author_id IS NOT NULL") != 0 {
		t.Fatal("portable history forged current account attribution")
	}
	var retained string
	if err := db.QueryRow("SELECT result FROM thought_archive_imports WHERE owner_user_id='destination'").Scan(&retained); err != nil || strings.Contains(retained, "document") || strings.Contains(retained, "go_protocol") {
		t.Fatal("terminal receipt retained business content", err)
	}
	replayed, err := store.ImportBackup(ctx, "destination", "portable-once", bytes.NewReader(content), options)
	if err != nil || !multitable.Equal(replayed, result) {
		t.Fatal("import replay duplicated resources", err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_note_history") != 6 {
		t.Fatal("replay appended history")
	}
	trashed, err := store.KnowledgeBases(ctx, "destination", "", true)
	if err != nil || len(trashed) != 1 || trashed[0].Revision != 0 {
		t.Fatal("trash metadata not retained", err)
	}
	if _, err := store.GetNote(ctx, "destination", result.Notes[0]); err == nil {
		t.Fatal("import reopened a trashed source library")
	}
	if _, err := store.TransitionKnowledge(ctx, "destination", result.Knowledge[0], "restore-imported", 0, true, context.Context.Err); err != nil {
		t.Fatal(err)
	}
	var tableID string
	if err := db.QueryRow("SELECT id FROM thought_notes WHERE kind='multitable'").Scan(&tableID); err != nil {
		t.Fatal(err)
	}
	current, err := store.GetNote(ctx, "destination", tableID)
	if err != nil || current.Revision != 2 {
		t.Fatal("table revision changed", err)
	}
	prior, err := store.TableHistorical(ctx, "destination", tableID, 1)
	if err != nil || len(prior.AssetIDs()) != 1 {
		t.Fatal("removed-field history original lost", err)
	}
	file, _, err := store.Assets.Content(ctx, "destination", prior.AssetIDs()[0])
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	if err := store.Assets.DeleteLibraryFile(ctx, "destination", prior.AssetIDs()[0], 0); err == nil {
		t.Fatal("restored historical original unpinned")
	}
	if _, err := store.GetNote(ctx, "owner", tableID); err == nil {
		t.Fatal("source account gained destination access")
	}
	if err := store.RecoverImportsExclusive(ctx); err != nil {
		t.Fatal(err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_note_history") != 6 {
		t.Fatal("restart replayed completed import")
	}
	entries, err := os.ReadDir(staging)
	if err != nil || len(entries) != 0 {
		t.Fatal("completed upload retained in staging", err)
	}
}

func TestPortableImportIntoExistingLibraryUsesCASAndDoesNotReplaceHomeOrMetadata(t *testing.T) {
	content := portableImportFixture(t)
	store, db, _ := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	staging := t.TempDir()
	expected := int64(0)
	options := ImportOptions{Into: base.ID, Expected: &expected, Staging: staging}
	result, err := store.ImportBackup(ctx, "owner", "into-current", bytes.NewReader(content), options)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Knowledge) != 1 || result.Knowledge[0] != base.ID || len(result.Notes) != 2 || rows(t, db, "SELECT count(*) FROM thought_knowledge_bases") != 1 || rows(t, db, "SELECT count(*) FROM thought_notes WHERE is_home=1") != 1 {
		t.Fatal("destination home replaced or duplicated")
	}
	current, err := store.GetKnowledge(ctx, "owner", base.ID)
	if err != nil || current.Title != base.Title || current.HomeID != base.HomeID || current.Revision != 1 || current.Deleted != nil {
		t.Fatal("destination metadata changed", err)
	}
	if _, err := store.ImportBackup(ctx, "owner", "stale-current", bytes.NewReader(content), options); err == nil {
		t.Fatal("stale destination accepted")
	}
	if rows(t, db, "SELECT count(*) FROM thought_notes") != 3 {
		t.Fatal("stale import left partial documents")
	}
	replayed, err := store.ImportBackup(ctx, "owner", "into-current", bytes.NewReader(content), options)
	if err != nil || !multitable.Equal(replayed, result) {
		t.Fatal("completed receipt lost because destination advanced", err)
	}
	options.Into = "missing"
	if _, err := store.ImportBackup(ctx, "owner", "into-current", bytes.NewReader(content), options); err == nil {
		t.Fatal("operation reused for a different destination")
	}
}

func TestImportRevocationAndPreflightFailureAbortBeforeBusinessCommit(t *testing.T) {
	content := portableImportFixture(t)
	for _, revoke := range []bool{true, false} {
		store, db, files := fixture(t)
		ctx := context.Background()
		calls := 0
		if !revoke {
			if _, err := db.Exec("CREATE TRIGGER injected_import_history BEFORE INSERT ON thought_note_history BEGIN SELECT RAISE(ABORT,'synthetic failure'); END"); err != nil {
				t.Fatal(err)
			}
		}
		options := ImportOptions{Staging: t.TempDir(), Authorize: func() error {
			calls++
			if revoke && calls == 2 {
				return fault.New(401, "revoked", "Synthetic revocation")
			}
			return nil
		}}
		if _, err := store.ImportBackup(ctx, "owner", "rejected-import", bytes.NewReader(content), options); err == nil {
			t.Fatal("rejected import succeeded")
		}
		if rows(t, db, "SELECT count(*) FROM thought_notes") != 0 || rows(t, db, "SELECT count(*) FROM thought_knowledge_bases") != 0 || rows(t, files, "SELECT count(*) FROM visual_assets") != 0 || rows(t, files, "SELECT count(*) FROM asset_reference_sets") != 0 {
			t.Fatal("failed preflight leaked business or asset metadata")
		}
		var state string
		if err := db.QueryRow("SELECT state FROM thought_archive_imports").Scan(&state); err != nil || state != "discarded" {
			t.Fatal("known abort not delivered", state, err)
		}
	}
}

func TestKnownImportCommitResumesAfterFileOrBusinessPublicationFailure(t *testing.T) {
	content := portableImportFixture(t)
	for _, failure := range []string{"assets", "business", "receipt"} {
		store, db, files := fixture(t)
		ctx := context.Background()
		calls := 0
		if failure == "receipt" {
			if _, err := db.Exec("CREATE TRIGGER injected_import_publish BEFORE UPDATE OF state ON thought_archive_imports WHEN NEW.state='published' BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
		} else if failure == "assets" {
			if _, err := files.Exec("CREATE TRIGGER injected_import_publish BEFORE INSERT ON visual_assets BEGIN SELECT RAISE(ABORT,'synthetic failure'); END"); err != nil {
				t.Fatal(err)
			}
		}
		options := ImportOptions{Staging: t.TempDir(), Authorize: func() error {
			calls++
			if failure == "business" && calls == 2 {
				_, err := db.Exec("CREATE TRIGGER injected_import_publish BEFORE INSERT ON thought_notes BEGIN SELECT RAISE(ABORT,'synthetic failure'); END")
				return err
			}
			return nil
		}}
		_, err := store.ImportBackup(ctx, "destination", "known-commit", bytes.NewReader(content), options)
		var public *fault.Error
		if !errors.As(err, &public) || public.Status != 503 {
			t.Errorf("%s failure did not report pending publication: %v", failure, err)
		}
		if rows(t, db, "SELECT count(*) FROM thought_notes") != 0 {
			t.Errorf("%s failure exposed half-restored business", failure)
		}
		var state string
		if err := db.QueryRow("SELECT state FROM thought_archive_imports").Scan(&state); err != nil || state != "commit" {
			t.Fatal("known commit converted to abort", state, err)
		}
		hash := sha256.Sum256(content)
		_, scope, _, err := thoughtImportIdentity("destination", "known-commit", hex.EncodeToString(hash[:]), "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, found, err := replay[ImportResult](ctx, db, scope); err != nil || found {
			t.Errorf("%s failure exposed a completed receipt: found=%t err=%v", failure, found, err)
		}
		if failure != "assets" {
			if _, err := store.CreateKnowledge(ctx, "owner", "while-pending", knowledgeInput(t, "Blocked"), Author{}, context.Context.Err); err == nil {
				t.Fatal("new write bypassed a pending commit")
			}
			if _, err := db.Exec("DROP TRIGGER injected_import_publish"); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := files.Exec("DROP TRIGGER injected_import_publish"); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.RecoverImportsExclusive(ctx); err != nil {
			t.Fatal("restart could not deliver known outcome", failure, err)
		}
		var retained string
		if err := db.QueryRow("SELECT result FROM thought_archive_imports WHERE state='published'").Scan(&retained); err != nil || strings.Contains(retained, "go_protocol") || strings.Contains(retained, "document") {
			t.Fatal("recovered receipt did not replace the plan", failure, err)
		}
		if rows(t, db, "SELECT count(*) FROM thought_notes") != 3 || rows(t, files, "SELECT count(*) FROM visual_assets") != 1 {
			t.Fatal("recovery duplicated or lost closure")
		}
		replayed, err := store.ImportBackup(ctx, "destination", "known-commit", bytes.NewReader(content), ImportOptions{Staging: options.Staging})
		if err != nil || len(replayed.Notes) != 2 {
			t.Fatal("known outcome receipt unavailable", err)
		}
		if rows(t, db, "SELECT count(*) FROM thought_note_history") != 6 {
			t.Fatal("recovery replayed history")
		}
	}
}

func TestIgnoredImportBatchWriteCannotPublish(t *testing.T) {
	content := portableImportFixture(t)
	for _, tc := range []struct {
		event  string
		status int
	}{
		{"INSERT ON thought_archive_imports", 503},
		{"UPDATE OF state ON thought_archive_imports WHEN NEW.state='commit'", 409},
	} {
		store, db, files := fixture(t)
		if _, err := db.Exec("CREATE TRIGGER ignore_import BEFORE " + tc.event + " BEGIN SELECT RAISE(IGNORE); END"); err != nil {
			t.Fatal(err)
		}
		_, err := store.ImportBackup(context.Background(), "destination", "ignored-import", bytes.NewReader(content), ImportOptions{Staging: t.TempDir()})
		var public *fault.Error
		if !errors.As(err, &public) || public.Status != tc.status {
			t.Errorf("%s: unexpected import error: %v", tc.event, err)
		}
		if rows(t, db, "SELECT count(*) FROM thought_notes") != 0 || rows(t, files, "SELECT count(*) FROM visual_assets") != 0 || rows(t, db, "SELECT count(*) FROM thought_archive_imports WHERE state!='discarded'") != 0 {
			t.Fatal("unconfirmed write leaked business or batch state", tc.event)
		}
		if tc.event == "INSERT ON thought_archive_imports" && rows(t, db, "SELECT count(*) FROM project_operation_receipts WHERE resource_kind='thought-archive-import'") != 0 {
			t.Error("unconfirmed staging reserved an orphaned operation")
		}
	}
}

func TestIgnoredImportAbortRemainsRecoverable(t *testing.T) {
	store, db, _ := fixture(t)
	ctx := context.Background()
	if _, err := db.Exec("INSERT INTO thought_archive_imports(owner_user_id,batch_id,source_sha256,state,updated_at) VALUES(?,?,?,'staging',?)", "owner", strings.Repeat("1", 32), strings.Repeat("2", 64), now()); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"abort", "discarded"} {
		if _, err := db.Exec("CREATE TRIGGER ignore_outcome BEFORE UPDATE OF state ON thought_archive_imports WHEN NEW.state='" + target + "' BEGIN SELECT RAISE(IGNORE); END"); err != nil {
			t.Fatal(err)
		}
		var public *fault.Error
		if err := store.RecoverImportsExclusive(ctx); !errors.As(err, &public) || public.Status != 503 {
			t.Errorf("ignored transition to %s was not reported: %v", target, err)
		}
		if _, err := db.Exec("DROP TRIGGER ignore_outcome"); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.RecoverImportsExclusive(ctx); err != nil || rows(t, db, "SELECT count(*) FROM thought_archive_imports WHERE state='discarded' AND result IS NULL") != 1 {
		t.Fatal("failed to recover the original abort", err)
	}
}

func knowledgeInput(t *testing.T, title string) document.KnowledgeInput {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"title": title})
	body, err := document.ParseKnowledge(raw, false)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func requireImportRevocationAfterUpload(t *testing.T, store *Store, request string, content []byte) {
	t.Helper()
	revoked := fault.New(401, "revoked", "Synthetic revocation")
	uploaded := false
	options := ImportOptions{
		Staging:        t.TempDir(),
		CompleteUpload: func() error { uploaded = true; return nil },
		Authorize: func() error {
			if uploaded {
				return revoked
			}
			return nil
		},
	}
	result, err := store.ImportBackup(t.Context(), "destination", request, bytes.NewReader(content), options)
	if !errors.Is(err, revoked) || !multitable.Equal(result, ImportResult{}) {
		t.Errorf("revocation during upload exposed %s result: notes=%d err=%v", request, len(result.Notes), err)
	}
}

func TestImportRevocationAfterDecisionPreservesOutcome(t *testing.T) {
	content := portableImportFixture(t)
	for _, pending := range []bool{false, true} {
		store, db, files := fixture(t)
		if pending {
			if _, err := db.Exec("CREATE TRIGGER hold_import BEFORE UPDATE OF state ON thought_archive_imports WHEN NEW.state='published' BEGIN SELECT RAISE(IGNORE); END"); err != nil {
				t.Fatal(err)
			}
		}
		revoked := fault.New(401, "revoked", "Synthetic revocation")
		options := ImportOptions{Staging: t.TempDir(), Authorize: func() error {
			// The decision writer is single-connection. Observe only committed state.
			if db.Stats().InUse == 0 && rows(t, db, "SELECT count(*) FROM thought_archive_imports WHERE state IN ('commit','published')") != 0 {
				return revoked
			}
			return nil
		}}
		result, err := store.ImportBackup(t.Context(), "destination", "decision", bytes.NewReader(content), options)
		if !errors.Is(err, revoked) || !multitable.Equal(result, ImportResult{}) {
			t.Errorf("revocation after decision exposed result: pending=%t notes=%d err=%v", pending, len(result.Notes), err)
		}
		if pending {
			if _, err := db.Exec("DROP TRIGGER hold_import"); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.ResumeImportOutcomes(t.Context()); err != nil {
			t.Fatal(err)
		}
		var raw string
		var saved ImportResult
		if err := db.QueryRow("SELECT result FROM thought_archive_imports WHERE state='published'").Scan(&raw); err != nil || json.Unmarshal([]byte(raw), &saved) != nil || len(saved.Notes) != 2 {
			t.Fatal("revocation undid a durable decision", err)
		}
		requireImportRevocationAfterUpload(t, store, "decision", content)
		replayed, err := store.ImportBackup(t.Context(), "destination", "decision", bytes.NewReader(content), ImportOptions{Staging: options.Staging})
		if err != nil || !multitable.Equal(replayed, saved) || rows(t, db, "SELECT count(*) FROM thought_note_history") != 6 || rows(t, files, "SELECT count(*) FROM visual_assets") != 1 {
			t.Fatal("authorized retry lost the receipt or repeated publication", err)
		}
	}
}

func TestLegacyPublishedImportReceiptDoesNotRecreatePurgedBusiness(t *testing.T) {
	content := portableImportFixture(t)
	store, db, _ := fixture(t)
	ctx := context.Background()
	staging := t.TempDir()
	hash := sha256.Sum256(content)
	key, _, request, err := thoughtImportIdentity("destination", "old-client-receipt", hex.EncodeToString(hash[:]), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	key.BatchID = strings.ReplaceAll(uuid.NewString(), "-", "")
	prior := ImportResult{Warnings: []string{}, Notes: []string{uuid.NewString()}, Knowledge: []string{uuid.NewString()}}
	raw, _ := json.Marshal(prior)
	if _, err := db.Exec("INSERT INTO thought_archive_imports(owner_user_id,batch_id,request_key,source_sha256,state,result,updated_at) VALUES(?,?,?,?,'published',?,?)", "destination", key.BatchID, request, key.SourceSHA, string(raw), now()); err != nil {
		t.Fatal(err)
	}
	requireImportRevocationAfterUpload(t, store, "old-client-receipt", content)
	for range 2 {
		result, err := store.ImportBackup(ctx, "destination", "old-client-receipt", bytes.NewReader(content), ImportOptions{Staging: staging})
		if err != nil || !multitable.Equal(result, prior) {
			t.Fatal("old provider receipt lost", err)
		}
	}
	if rows(t, db, "SELECT count(*) FROM thought_notes") != 0 || rows(t, db, "SELECT count(*) FROM thought_archive_imports") != 1 {
		t.Fatal("legacy completed import recreated purged content")
	}
}

func TestExclusiveImportRecoveryDeliversLegacyCommitAndAbortsOnlyUncommittedStaging(t *testing.T) {
	store, db, files := fixture(t)
	ctx := context.Background()
	base := knowledge(t, store)
	key := assets.ArchiveKey{BatchID: strings.Repeat("1", 32), SourceSHA: strings.Repeat("2", 64)}
	manifest := assets.ThoughtArchiveManifest{}
	if _, err := store.Assets.SealThoughtArchive(ctx, "owner", key, manifest); err != nil {
		t.Fatal(err)
	}
	digest, _ := manifest.Fingerprint()
	prior := ImportResult{Warnings: []string{}, Notes: []string{}, Knowledge: []string{base.ID}}
	raw, _ := json.Marshal(prior)
	if _, err := db.Exec("INSERT INTO thought_archive_imports(owner_user_id,batch_id,source_sha256,manifest_sha256,state,result,updated_at) VALUES(?,?,?,?,'commit',?,?)", "owner", key.BatchID, key.SourceSHA, digest, string(raw), now()); err != nil {
		t.Fatal(err)
	}
	staging := assets.ArchiveKey{BatchID: strings.Repeat("3", 32), SourceSHA: strings.Repeat("4", 64)}
	if _, err := db.Exec("INSERT INTO thought_archive_imports(owner_user_id,batch_id,source_sha256,state,updated_at) VALUES(?,?,?,'staging',?)", "owner", staging.BatchID, staging.SourceSHA, now()); err != nil {
		t.Fatal(err)
	}
	if err := store.RecoverImportsExclusive(ctx); err != nil {
		t.Fatal(err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_archive_imports WHERE state='published'") != 1 || rows(t, db, "SELECT count(*) FROM thought_archive_imports WHERE state='discarded' AND result IS NULL") != 1 {
		t.Fatal("legacy outcomes or SQL NULL changed")
	}
	if rows(t, db, "SELECT count(*) FROM thought_notes") != 1 || rows(t, db, "SELECT count(*) FROM thought_note_history") != 1 || rows(t, files, "SELECT count(*) FROM asset_thought_archive_batches WHERE state='published'") != 1 {
		t.Fatal("legacy commit replayed business writes")
	}
}

func TestImportRechecksAccessAfterAcquiringDecisionWriter(t *testing.T) {
	content := portableImportFixture(t)
	store, db, files := fixture(t)
	ctx := t.Context()
	revoked := fault.New(401, "revoked", "Synthetic revocation")
	// No other operations use the fixture's single connection. Only a
	// confirmation made inside the decision transaction can see the loss.
	options := ImportOptions{Staging: t.TempDir(), Authorize: func() error {
		if db.Stats().InUse != 0 {
			return revoked
		}
		return nil
	}}
	result, err := store.ImportBackup(ctx, "destination", "scope-change", bytes.NewReader(content), options)
	if !errors.Is(err, revoked) || !multitable.Equal(result, ImportResult{}) {
		t.Fatal("lost authorization published a receipt", err)
	}
	if rows(t, db, "SELECT count(*) FROM thought_archive_imports WHERE state='discarded'") != 1 ||
		rows(t, db, "SELECT count(*) FROM thought_knowledge_bases") != 0 ||
		rows(t, files, "SELECT count(*) FROM visual_assets") != 0 {
		t.Fatal("revocation did not discard the staged import")
	}
	options.Authorize = func() error { return nil }
	saved, err := store.ImportBackup(ctx, "destination", "after-regrant", bytes.NewReader(content), options)
	if err != nil || len(saved.Knowledge) != 1 || rows(t, db, "SELECT count(*) FROM thought_knowledge_bases") != 1 {
		t.Fatal("authorized import did not create a single copy", err)
	}
}
