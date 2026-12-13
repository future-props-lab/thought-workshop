package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/assets"
	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
	"github.com/google/uuid"
)

var thoughtArchiveRequest = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var thoughtArchiveContentType = regexp.MustCompile(`^[a-z0-9.+-]+/[a-z0-9.+-]+$`)

type ImportOptions struct {
	Into     string
	Expected *int64
	Staging  string
	Author   Author
	// Authorize checks the independent identity service. It may run while the
	// import holds the business writer and must not re-enter this store.
	Authorize      func() error
	CompleteUpload func() error
}

func thoughtImportIdentity(owner, request, source, into string, expected *int64) (assets.ArchiveKey, operations.Scope, string, error) {
	if !thoughtArchiveRequest.MatchString(request) {
		return assets.ArchiveKey{}, operations.Scope{}, "", fault.New(422, "invalid_request_id", "归档请求标识无效")
	}
	var target any
	if into != "" {
		target = into
	}
	raw, err := jsonio.PythonJSONASCIICompact([]any{source, target, expected})
	if err != nil {
		return assets.ArchiveKey{}, operations.Scope{}, "", err
	}
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	if request == "hub-content" {
		request = "hub-" + hash
	}
	batch := sha256.Sum256([]byte("thought-import-batch\x00" + owner + "\x00" + request))
	key := assets.ArchiveKey{BatchID: hex.EncodeToString(batch[:16]), SourceSHA: hash}
	scope := operations.Scope{Owner: owner, Kind: "thought-archive-import", Resource: key.BatchID, Request: uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-import-request\x00"+request)).String(), Fingerprint: hash}
	return key, scope, request, nil
}

// ImportBackup validates and privately stages a bounded upload. Only after an
// explicit authorization refresh and successful local preflight does it save
// a durable commit plan. Retries deliver that plan; they never parse it again
// as a new import or generate another set of business identities.
func (s *Store) ImportBackup(ctx context.Context, owner, request string, upload io.Reader, options ImportOptions) (result ImportResult, err error) {
	into, expected, staging, author, authorize := options.Into, options.Expected, options.Staging, options.Author, options.Authorize
	if s.Assets == nil {
		return result, fault.New(503, "archive_unavailable", "归档素材组件尚未连接")
	}
	if into != "" && (expected == nil || *expected < 0) {
		return result, fault.New(422, "validation_error", "导入当前知识库需要修订号")
	}
	if !thoughtArchiveRequest.MatchString(request) {
		return result, fault.New(422, "invalid_request_id", "归档请求标识无效")
	}
	unlock, err := s.lock(ctx)
	if err != nil {
		return result, err
	}
	defer unlock()
	refresh := func(context.Context) error {
		if authorize != nil {
			return authorize()
		}
		return nil
	}
	if err := refresh(ctx); err != nil {
		return result, err
	}
	staged, err := stageBackupArchive(ctx, upload, staging)
	if err != nil {
		return result, err
	}
	defer staged.Close()
	if options.CompleteUpload != nil {
		if err := options.CompleteUpload(); err != nil {
			return result, err
		}
	}
	key, scope, effectiveRequest, err := thoughtImportIdentity(owner, request, staged.SourceSHA, into, expected)
	if err != nil {
		return result, err
	}
	read := operations.AuthorizedReplay(ctx, scope, refresh, replay[ImportResult])
	if saved, found, err := read(s.db); found || err != nil {
		return saved, err
	}
	state := ""
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var source, batch string
		err := tx.QueryRowContext(ctx, "SELECT batch_id,source_sha256,state FROM thought_archive_imports WHERE owner_user_id=? AND request_key=?", owner, effectiveRequest).Scan(&batch, &source, &state)
		if err == nil {
			if source != key.SourceSHA {
				return fault.New(409, "idempotency_conflict", "同一导入编号不能用于不同文件或目标")
			}
			key.BatchID = batch
			scope.Resource = batch
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		var active int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM thought_archive_imports WHERE owner_user_id=? AND source_sha256=? AND state IN ('staging','retry','commit')", owner, key.SourceSHA).Scan(&active); err != nil {
			return err
		}
		if active != 0 {
			return fault.New(409, "archive_pending", "同一备份正在导入，请核对原回执")
		}
		state = "new"
		return operations.RequireProjectInsert(tx.ExecContext(ctx, "INSERT INTO thought_archive_imports(owner_user_id,batch_id,request_key,source_sha256,state,updated_at) VALUES(?,?,?,?,'staging',?)", owner, key.BatchID, effectiveRequest, key.SourceSHA, now()))
	})
	if err != nil {
		return result, err
	}
	defer func() {
		if state == "new" && err != nil {
			s.abortThoughtImport(owner, key)
		}
	}()
	if err := operations.Reserve(ctx, s.db, scope); err != nil {
		return result, err
	}
	// A durable outcome must settle independently of the caller's access.
	// Only the request path rechecks access before returning the receipt.
	authorizedResult := func(saved ImportResult, err error) (ImportResult, error) {
		if denied := refresh(ctx); denied != nil {
			return ImportResult{}, denied
		}
		return saved, err
	}
	if state == "commit" || state == "published" {
		result, err = s.deliverThoughtImport(ctx, owner, key)
		if err == nil {
			err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error { return operations.Record(ctx, tx, scope, result) })
		}
		return authorizedResult(result, err)
	}
	if state != "new" {
		return result, fault.New(409, "archive_pending", "归档请求正在处理或已中止")
	}
	files := map[string]string{}
	metadata := map[string]assets.Asset{}
	fileKeys := []assets.ArchiveFileKey{}
	for ordinal, asset := range staged.Payload.Assets {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		original := staged.Files[asset.ID]
		file, err := os.OpenFile(original.Path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return result, err
		}
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() != original.Bytes {
			file.Close()
			return result, invalidBackup()
		}
		content, readErr := io.ReadAll(backupReader{Context: ctx, Reader: io.LimitReader(file, (200<<20)+1)})
		closeErr := file.Close()
		if readErr != nil {
			return result, readErr
		}
		if closeErr != nil {
			return result, closeErr
		}
		mime, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(asset.ContentType)), ";")
		if !thoughtArchiveContentType.MatchString(mime) {
			mime = "application/octet-stream"
		}
		description := assets.ThoughtArchiveDescription{Kind: "attachment", Filename: filepath.Base(asset.Filename), MIME: mime, Bytes: original.Bytes, SHA: original.SHA}
		row, err := s.Assets.StageThoughtArchive(ctx, owner, key, ordinal, description, content)
		if err != nil {
			return result, err
		}
		if _, exists := metadata[row.ID]; exists {
			return result, invalidBackup()
		}
		files[asset.ID] = row.ID
		metadata[row.ID] = row
		digest, err := description.Fingerprint()
		if err != nil {
			return result, err
		}
		fileKeys = append(fileKeys, assets.ArchiveFileKey{Ordinal: ordinal, DescriptorSHA: digest})
	}
	plan, err := s.buildThoughtImportPlan(ctx, owner, key, staged.Payload, files, metadata, fileKeys, scope, into, expected, author)
	if err != nil {
		return result, err
	}
	// Prove the entire business closure against the current destination before
	// recording an irrevocable source decision. This transaction always rolls
	// back, including the destination's reserved directory revision.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	err = persistThoughtImport(ctx, tx, owner, plan)
	rollbackErr := tx.Rollback()
	if err != nil {
		return result, err
	}
	if rollbackErr != nil {
		return result, rollbackErr
	}
	if _, err := s.Assets.SealThoughtArchive(ctx, owner, key, plan.Manifest); err != nil {
		return result, err
	}
	digest, err := plan.Manifest.Fingerprint()
	if err != nil {
		return result, err
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return result, err
	}
	if len(raw) > 64<<20 {
		return result, fault.New(413, "archive_capacity", "导入提交清单超过大小限制")
	}
	if err := refresh(ctx); err != nil {
		return result, err
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var current string
		if err := tx.QueryRowContext(ctx, "SELECT state FROM thought_archive_imports WHERE owner_user_id=? AND batch_id=? AND source_sha256=?", owner, key.BatchID, key.SourceSHA).Scan(&current); err != nil {
			return err
		}
		if current != "staging" {
			return fault.New(409, "archive_outcome_conflict", "归档源状态已变化")
		}
		// Waiting for the writer can outlive the access checked before the transaction.
		// A recorded decision must still settle during recovery.
		if err := refresh(ctx); err != nil {
			return err
		}
		return operations.RequireProjectUpdate(tx.ExecContext(ctx, "UPDATE thought_archive_imports SET state='commit',manifest_sha256=?,result=?,updated_at=? WHERE owner_user_id=? AND batch_id=? AND state='staging'", digest, string(raw), now(), owner, key.BatchID))
	})
	if err != nil {
		return result, err
	}
	state = "commit"
	return authorizedResult(s.deliverThoughtImport(ctx, owner, key))
}

func (s *Store) abortThoughtImport(owner string, key assets.ArchiveKey) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE thought_archive_imports SET state='abort',updated_at=? WHERE owner_user_id=? AND batch_id=? AND source_sha256=? AND state IN ('staging','retry')", now(), owner, key.BatchID, key.SourceSHA)
		return err
	})
	if err != nil {
		return err
	}
	var state string
	if err := s.db.QueryRowContext(ctx, "SELECT state FROM thought_archive_imports WHERE owner_user_id=? AND batch_id=? AND source_sha256=?", owner, key.BatchID, key.SourceSHA).Scan(&state); err != nil {
		return err
	}
	// A durable decision can win a conditional abort. An unconfirmed abort
	// must still block exclusive recovery while the batch remains staged.
	if state == "staging" || state == "retry" {
		return fault.New(503, "archive_pending", "归档中止尚未确认")
	}
	if state != "abort" {
		return nil
	}
	_, err = s.deliverThoughtImport(ctx, owner, key)
	return err
}

func (s *Store) deliverThoughtImport(ctx context.Context, owner string, key assets.ArchiveKey) (result ImportResult, err error) {
	var state string
	var digest, raw sql.NullString
	if err := s.db.QueryRowContext(ctx, "SELECT state,manifest_sha256,result FROM thought_archive_imports WHERE owner_user_id=? AND batch_id=? AND source_sha256=?", owner, key.BatchID, key.SourceSHA).Scan(&state, &digest, &raw); err != nil {
		return result, err
	}
	if state == "discarded" {
		return result, nil
	}
	if state != "commit" && state != "abort" && state != "published" {
		return result, fault.New(409, "archive_pending", "归档源结果尚未确定")
	}
	var plan thoughtImportPlan
	if state == "commit" || state == "published" {
		if !raw.Valid || json.Unmarshal([]byte(raw.String), &plan) != nil {
			return result, invalidBackup()
		}
		if plan.Protocol == 2 {
			if plan.Scope.Owner != owner || plan.Scope.Resource != key.BatchID || plan.Scope.Kind != "thought-archive-import" {
				return result, invalidBackup()
			}
			result = plan.Output
		} else if json.Unmarshal([]byte(raw.String), &result) != nil || result.Notes == nil || result.Knowledge == nil || result.Warnings == nil {
			return result, invalidBackup()
		}
	}
	if state == "published" {
		return result, nil
	}
	// A recovered plan already owns its reservation. After a restart the
	// SQLite connection is new, and Reserve has not prepared its TEMP store.
	if state == "commit" && plan.Protocol == 2 {
		if err := operations.PrepareSession(ctx, s.db); err != nil {
			return result, fault.New(503, "archive_pending", "归档已保存，等待业务发布")
		}
	}
	if _, err := s.Assets.SettleThoughtArchive(ctx, owner, key, state == "commit", digest.String); err != nil {
		return result, fault.New(503, "archive_pending", "归档已保存，等待素材结算")
	}
	err = sqlite.Transaction(ctx, s.db, func(tx *sql.Tx) error {
		var fresh string
		if err := tx.QueryRowContext(ctx, "SELECT state FROM thought_archive_imports WHERE owner_user_id=? AND batch_id=? AND source_sha256=?", owner, key.BatchID, key.SourceSHA).Scan(&fresh); err != nil {
			return err
		}
		if fresh == "published" || fresh == "discarded" {
			return nil
		}
		if fresh != state {
			return fault.New(409, "archive_outcome_conflict", "归档源结果已变化")
		}
		target := "discarded"
		if state == "commit" {
			target = "published"
			if plan.Protocol == 2 {
				if err := persistThoughtImport(ctx, tx, owner, plan); err != nil {
					return err
				}
				if err := operations.Record(ctx, tx, plan.Scope, result); err != nil {
					return err
				}
			}
		}
		// Completed receipts retain only IDs and warnings. Keeping an entire
		// restored document in the receipt would defeat later permanent purge.
		var output any
		if raw.Valid {
			output = raw.String
		}
		if state == "commit" && plan.Protocol == 2 {
			encoded, err := json.Marshal(result)
			if err != nil {
				return err
			}
			output = string(encoded)
		}
		return operations.RequireProjectUpdate(tx.ExecContext(ctx, "UPDATE thought_archive_imports SET state=?,result=?,updated_at=? WHERE owner_user_id=? AND batch_id=? AND state=?", target, output, now(), owner, key.BatchID, state))
	})
	if err != nil {
		return result, fault.New(503, "archive_pending", "归档已保存，等待业务发布")
	}
	return result, nil
}
