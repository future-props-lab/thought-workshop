package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/privatefile"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/sourcebusiness"
	"github.com/future-props-lab/fpl-core/maintenance/publication"
)

// SourceUploadHistory retains frozen, unexecuted legacy uploads. It neither
// confirms their remote result nor permits replay. Only exact unchanged rows
// with their complete staged bytes are detached from this process's live fence.
type SourceUploadHistory struct {
	root, owner, plan string
	rows              map[string]sourceUploadRow
}
type sourceUploadRow struct {
	Owner, Request, DescriptorSHA, Descriptor, State, Created, Updated string
	Result                                                             sql.NullString
}
type sourceUploadDescription struct {
	Kind     string `json:"kind"`
	Filename string `json:"filename"`
	MIME     string `json:"mime_type"`
	Bytes    int64  `json:"byte_size"`
	SHA256   string `json:"content_sha256"`
}

var sourceUploadSegment = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
var sourceUploadHash = regexp.MustCompile(`^[a-f0-9]{64}$`)

const sourceUploadColumns = `owner_user_id,request_id,descriptor_sha256,CAST(descriptor AS TEXT),state,CAST(result AS TEXT),CAST(created_at AS TEXT),CAST(updated_at AS TEXT)`

func scanSourceUpload(rows interface{ Scan(...any) error }) (r sourceUploadRow, e error) {
	e = rows.Scan(&r.Owner, &r.Request, &r.DescriptorSHA, &r.Descriptor, &r.State, &r.Result, &r.Created, &r.Updated)
	return
}
func sourceUploadKey(r sourceUploadRow) string { return r.Owner + "\x00" + r.Request }
func OpenSourceUploadHistory(ctx context.Context, root string, p publication.Provider) (*SourceUploadHistory, error) {
	if p.Version != 1 || p.Application != "dsh-thought-workshop" || p.State != "verified_stopped" || p.Sidefiles.Provider != "dsh-thought-workshop-history" || p.Sidefiles.ManifestSHA256 != p.Source.ManifestSHA256 {
		return nil, fmt.Errorf("来源上传保全范围未确认")
	}
	h := &SourceUploadHistory{root: filepath.Join(root, "source-history"), owner: p.AccountID, plan: p.Sidefiles.PlanSHA256, rows: map[string]sourceUploadRow{}}
	receipt, e := sourcebusiness.VerifyTree(ctx, h.root, h.plan)
	if e != nil || receipt != p.Sidefiles {
		return nil, fmt.Errorf("来源上传保全回执未确认")
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(h.root, "files/service.db")}
	values := u.Query()
	values.Set("mode", "ro")
	values.Set("immutable", "1")
	values.Add("_pragma", "query_only(1)")
	u.RawQuery = values.Encode()
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return nil, e
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	rows, e := db.QueryContext(ctx, `SELECT `+sourceUploadColumns+` FROM thought_upload_intents WHERE owner_user_id=? AND state='staged'`, p.AccountID)
	if e != nil {
		return nil, e
	}
	for rows.Next() {
		r, e := scanSourceUpload(rows)
		if e != nil {
			rows.Close()
			return nil, e
		}
		var d sourceUploadDescription
		if !sourceUploadSegment.MatchString(r.Owner) || !sourceUploadSegment.MatchString(r.Request) || !sourceUploadHash.MatchString(r.DescriptorSHA) || json.Unmarshal([]byte(r.Descriptor), &d) != nil || !sourceUploadHash.MatchString(d.SHA256) || d.Bytes < 1 || d.Bytes > 200<<20 || r.Result.Valid && r.Result.String != "null" {
			rows.Close()
			return nil, fmt.Errorf("来源上传意图未确认")
		}
		// The complete tree receipt binds both the unchanged source row and this
		// exact staged file; existence alone never proves a delivered upload.
		if e = h.checkStaging(ctx, r); e != nil {
			rows.Close()
			return nil, e
		}
		h.rows[sourceUploadKey(r)] = r
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	if _, e = sourcebusiness.VerifyTree(ctx, h.root, h.plan); e != nil {
		return nil, e
	}
	return h, nil
}
func (h *SourceUploadHistory) retained(ctx context.Context, r sourceUploadRow) (bool, error) {
	if h == nil || r.Owner != h.owner || r.State != "staged" {
		return false, nil
	}
	expected, ok := h.rows[sourceUploadKey(r)]
	if !ok || r != expected {
		return false, nil
	}
	if _, e := sourcebusiness.VerifyTree(ctx, h.root, h.plan); e != nil {
		return false, e
	}
	if e := h.checkStaging(ctx, r); e != nil {
		return false, e
	}
	return true, nil
}

// SourceRecoverySummary exposes a pending result, not completion or a retry.
type SourceRecoverySummary struct {
	PendingUploads   int  `json:"pending_uploads"`
	PreservedUnknown int  `json:"preserved_unknown"`
	Replayed         bool `json:"replayed"`
}

func (s *Store) SourceRecovery(ctx context.Context, owner string) (out SourceRecoverySummary, e error) {
	rows, e := s.db.QueryContext(ctx, `SELECT `+sourceUploadColumns+` FROM thought_upload_intents WHERE owner_user_id=? AND state NOT IN ('confirmed','aborted')`, owner)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		r, e := scanSourceUpload(rows)
		if e != nil {
			return out, e
		}
		out.PendingUploads++
		retained, e := s.SourceUploads.retained(ctx, r)
		if e != nil {
			return out, e
		}
		if retained {
			out.PreservedUnknown++
		}
	}
	return out, rows.Err()
}
func (s *Store) uploadLifecycleBlockers(ctx context.Context) ([]string, error) {
	rows, e := s.db.QueryContext(ctx, `SELECT `+sourceUploadColumns+` FROM thought_upload_intents WHERE state NOT IN ('confirmed','aborted')`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	states := []string{}
	for rows.Next() {
		r, e := scanSourceUpload(rows)
		if e != nil {
			return nil, e
		}
		retained, e := s.SourceUploads.retained(ctx, r)
		if e != nil {
			return nil, e
		}
		if !retained {
			states = append(states, r.State)
		}
	}
	return states, rows.Err()
}

func (h *SourceUploadHistory) checkStaging(ctx context.Context, r sourceUploadRow) error {
	var d sourceUploadDescription
	if json.Unmarshal([]byte(r.Descriptor), &d) != nil || d.Bytes < 1 || d.Bytes > 200<<20 || !sourceUploadHash.MatchString(d.SHA256) {
		return fmt.Errorf("来源上传暂存描述未确认")
	}
	directory, e := privatefile.OpenDirectory(h.root, "files/upload-staging/"+r.Owner, false)
	if e != nil {
		return e
	}
	defer directory.Close()
	f, e := directory.Open(r.Request+".upload", d.Bytes)
	if e != nil {
		return e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil || before.Size() != d.Bytes {
		return fmt.Errorf("来源上传暂存长度不符")
	}
	hash := sha256.New()
	buffer := make([]byte, 64<<10)
	reader := io.NewSectionReader(f, 0, d.Bytes+1)
	var count int64
	for {
		if e = ctx.Err(); e != nil {
			return e
		}
		n, e := reader.Read(buffer)
		if n > 0 {
			hash.Write(buffer[:n])
			count += int64(n)
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
	}
	if count != d.Bytes || hex.EncodeToString(hash.Sum(nil)) != d.SHA256 {
		return fmt.Errorf("来源上传暂存完整摘要不符")
	}
	after, e := f.Stat()
	if e != nil || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return fmt.Errorf("来源上传暂存读取期间变化")
	}
	other, e := directory.Open(r.Request+".upload", d.Bytes)
	if e != nil {
		return e
	}
	defer other.Close()
	current, e := other.Stat()
	if e != nil || !os.SameFile(after, current) {
		return fmt.Errorf("来源上传暂存路径变化")
	}
	return ctx.Err()
}
