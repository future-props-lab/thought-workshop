package migration

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
)

type sourceScope struct{ owner, note, book, fieldType, table string }
type selector struct {
	ctx                    context.Context
	owner, table, kind, id string
	historical, archived   bool
	index                  map[string]sourceScope
	pins                   map[string]map[string]bool
	summary                SourceBusinessSummary
	yield                  func(SourceBusinessFact) error
	emitted                func(SourceBusinessFact)
	journalNote            string
	journal                map[string]json.RawMessage
	journalRevision        int64
}

func (s *selector) unresolved(code string) {
	for _, v := range s.summary.Unresolved {
		if v == code {
			return
		}
	}
	s.summary.Unresolved = append(s.summary.Unresolved, code)
}
func (s *selector) scope(kind, id string, allowMissing bool) error {
	if !sourceID(id) {
		return ErrSourceBusiness
	}
	s.kind, s.id = kind, id
	value, present := s.index[kind+":"+id]
	if present && value.owner != s.owner {
		return ErrSourceBusiness
	}
	if !present && !allowMissing {
		return ErrSourceBusiness
	}
	s.archived = !present
	return nil
}
func (s *selector) emit(kind, id, field string) error {
	if id == "" {
		return nil
	}
	if !sourceID(id) || s.ctx.Err() != nil {
		return ErrSourceBusiness
	}
	f := SourceBusinessFact{OwnerID: s.owner, ResourceKind: s.kind, ResourceID: s.id, Kind: kind, ID: id, Table: s.table, Field: field, Historical: s.historical, Archived: s.archived}
	if e := s.yield(f); e != nil {
		return e
	}
	s.emitted(f)
	s.summary.References++
	if kind != "asset" && kind != "resource" && kind != "note_reference" {
		s.summary.ExternalReferences++
	}
	if s.historical || s.archived {
		s.summary.HistoricalReferences++
	}
	return nil
}
func (s *selector) asset(v any, field string) error {
	if v == nil {
		return nil
	}
	id, ok := v.(string)
	if !ok {
		return ErrSourceBusiness
	}
	return s.emit("asset", id, field)
}
func (s *selector) ids(v any, field string) error {
	a, e := sourceArray(v)
	if e != nil {
		return e
	}
	for _, v := range a {
		if e = s.asset(v, field+"[]"); e != nil {
			return e
		}
	}
	return nil
}
func (s *selector) noteRef(v any, field string) error {
	if v == nil {
		return nil
	}
	id, ok := v.(string)
	if !ok {
		return ErrSourceBusiness
	}
	if id == "" {
		return nil
	}
	if n, exists := s.index["note:"+id]; exists && n.owner != s.owner {
		return ErrSourceBusiness
	}
	return s.emit("note_reference", id, field)
}
func sourceValue(row map[string]any, key string) (any, error) {
	if row[key] == nil {
		return nil, nil
	}
	b := sourceText(row[key])
	if b == "" || len(b) > maxSourceCell {
		return nil, ErrSourceBusiness
	}
	return decodeSourceJSON([]byte(b))
}
func sourceMap(row map[string]any, key string) (map[string]any, error) {
	v, e := sourceValue(row, key)
	if e != nil {
		return nil, e
	}
	return sourceObject(v)
}
func (s *selector) parent(kind, id string) (sourceScope, error) {
	v, ok := s.index[kind+":"+id]
	if !ok {
		return v, ErrSourceBusiness
	}
	return v, nil
}
func (s *selector) loadIndexes(db *sql.DB) error {
	specs := []struct{ kind, table, columns, parent string }{
		{"knowledge-base", "thought_knowledge_bases", "id,owner_user_id", ""},
		{"note", "thought_notes", "id,owner_user_id,knowledge_base_id,parent_id", "knowledge-base"},
		{"template", "thought_templates", "id,owner_user_id", ""},
		{"publication", "thought_publications", "id,owner_user_id,knowledge_base_id", "knowledge-base"},
		{"history", "thought_note_history", "id,note_id", "note"},
		{"table", "thought_data_tables", "id,note_id", "note"},
		{"field", "thought_data_fields", "id,table_id,type", "table"},
		{"view", "thought_data_views", "id,table_id", "table"},
		{"binding", "thought_sync_bindings", "id,owner_user_id,note_id", "note"},
		{"sync", "thought_sync_tasks", "id,owner_user_id,note_id,binding_id", ""},
	}
	for _, spec := range specs {
		columns := strings.Split(spec.columns, ",")
		checks := []string{}
		for _, c := range columns {
			checks = append(checks, "length(CAST("+quote(c)+" AS BLOB))>128")
		}
		var bad int
		if db.QueryRowContext(s.ctx, "SELECT EXISTS(SELECT 1 FROM "+quote(spec.table)+" WHERE "+strings.Join(checks, " OR ")+")").Scan(&bad) != nil || bad != 0 {
			return ErrSourceBusiness
		}
		rows, e := db.QueryContext(s.ctx, "SELECT "+spec.columns+" FROM "+quote(spec.table)+" ORDER BY id")
		if e != nil {
			return ErrSourceBusiness
		}
		n := 0
		for rows.Next() {
			n++
			values := make([]sql.NullString, len(columns))
			ptr := make([]any, len(values))
			for i := range values {
				ptr[i] = &values[i]
			}
			if n > maxSourceIdentities || rows.Scan(ptr...) != nil {
				rows.Close()
				return ErrSourceBusiness
			}
			v := []string{}
			for _, value := range values {
				v = append(v, value.String)
			}
			if !sourceID(v[0]) {
				rows.Close()
				return ErrSourceBusiness
			}
			scope := sourceScope{}
			if columns[1] == "owner_user_id" {
				if !sourceID(v[1]) {
					rows.Close()
					return ErrSourceBusiness
				}
				scope.owner = v[1]
				if spec.parent != "" {
					p, e := s.parent(spec.parent, v[2])
					if e != nil || p.owner != scope.owner {
						rows.Close()
						return ErrSourceBusiness
					}
					scope.book = p.book
					scope.note = p.note
					if spec.parent == "knowledge-base" {
						scope.book = v[2]
					} else {
						scope.note = v[2]
					}
				}
				if spec.kind == "knowledge-base" {
					scope.book = v[0]
				}
				if spec.kind == "note" {
					scope.note = v[0]
				}
				if spec.kind == "sync" {
					scope.note = v[2]
					if p, ok := s.index["note:"+v[2]]; ok {
						if p.owner != scope.owner {
							rows.Close()
							return ErrSourceBusiness
						}
						scope.book = p.book
					}
					if b, ok := s.index["binding:"+v[3]]; ok && (b.owner != scope.owner || b.note != scope.note) {
						rows.Close()
						return ErrSourceBusiness
					}
				}
			} else {
				p, e := s.parent(spec.parent, v[1])
				if e != nil {
					rows.Close()
					return e
				}
				scope = p
				if spec.parent == "note" {
					scope.note = v[1]
				}
				if spec.parent == "table" {
					scope.table = v[1]
				}
				if spec.kind == "field" {
					scope.fieldType = v[2]
				}
			}
			s.index[spec.kind+":"+v[0]] = scope
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return ErrSourceBusiness
		}
	}
	// Parent IDs are optional and can refer forward; verify after the complete
	// note index exists. Missing genuine FKs were already rejected by SQLite.
	rows, e := db.QueryContext(s.ctx, `SELECT id,parent_id FROM thought_notes WHERE parent_id IS NOT NULL`)
	if e != nil {
		return ErrSourceBusiness
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent string
		if rows.Scan(&id, &parent) != nil {
			return ErrSourceBusiness
		}
		a, b := s.index["note:"+id], s.index["note:"+parent]
		if a.owner != b.owner || a.book != b.book {
			return ErrSourceBusiness
		}
	}
	return rows.Err()
}

// Each join is provider-owned and fixed; it selects the owning account, never
// author_id/publisher_id/member user_id as a replacement for resource ownership.
func ownerWhere(table string) string {
	switch table {
	case "thought_knowledge_bases", "thought_notes", "thought_templates", "thought_publications", "thought_sync_bindings", "thought_sync_tasks", "thought_reference_mutations", "thought_archive_imports", "thought_community_upload_intents", "thought_upload_intents", "thought_official_import_receipts", "thought_official_sources", "thought_import_receipts", "thought_saved_filters", "thought_reading_states", "project_operation_receipts":
		return "owner_user_id=?"
	case "thought_community_favorites":
		return "user_id=?"
	case "thought_article_members", "thought_published_articles":
		return "publication_id IN(SELECT id FROM thought_publications WHERE owner_user_id=?)"
	case "thought_checkpoints", "thought_note_history", "thought_note_assets", "thought_data_tables", "thought_data_changes", "thought_data_assets", "thought_document_references", "thought_community_uploads":
		return "note_id IN(SELECT id FROM thought_notes WHERE owner_user_id=?)"
	case "thought_history_assets":
		return "history_id IN(SELECT h.id FROM thought_note_history h JOIN thought_notes n ON n.id=h.note_id WHERE n.owner_user_id=?)"
	case "thought_template_assets":
		return "template_id IN(SELECT id FROM thought_templates WHERE owner_user_id=?)"
	case "thought_data_fields", "thought_data_records", "thought_data_views":
		return "table_id IN(SELECT t.id FROM thought_data_tables t JOIN thought_notes n ON n.id=t.note_id WHERE n.owner_user_id=?)"
	case "thought_sync_steps", "thought_sync_assets":
		return "task_id IN(SELECT id FROM thought_sync_tasks WHERE owner_user_id=?)"
	}
	return ""
}
func (s *selector) loadPins(db *sql.DB) error {
	for _, spec := range []struct{ table, parent, kind string }{{"thought_note_assets", "note_id", "note"}, {"thought_history_assets", "history_id", "history"}, {"thought_template_assets", "template_id", "template"}, {"thought_data_assets", "note_id", "data"}, {"thought_sync_assets", "task_id", "sync"}} {
		var tooBig int
		where := ownerWhere(spec.table)
		if db.QueryRowContext(s.ctx, "SELECT EXISTS(SELECT 1 FROM "+quote(spec.table)+" WHERE "+where+" AND (length("+quote(spec.parent)+")>128 OR length(asset_id)>128))", s.owner).Scan(&tooBig) != nil || tooBig != 0 {
			return ErrSourceBusiness
		}
		rows, e := db.QueryContext(s.ctx, "SELECT "+quote(spec.parent)+",asset_id FROM "+quote(spec.table)+" WHERE "+where, s.owner)
		if e != nil {
			return ErrSourceBusiness
		}
		n := 0
		for rows.Next() {
			n++
			var parent, id string
			if n > maxSourceIdentities || rows.Scan(&parent, &id) != nil || !sourceID(parent) || !sourceID(id) {
				rows.Close()
				return ErrSourceBusiness
			}
			key := spec.kind + ":" + parent
			if s.pins[key] == nil {
				s.pins[key] = map[string]bool{}
			}
			s.pins[key][id] = true
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return ErrSourceBusiness
		}
	}
	return nil
}
func (s *selector) verifyPins(key string, ids []string, exact bool) {
	found := map[string]bool{}
	for _, id := range ids {
		found[id] = true
		if !s.pins[key][id] {
			s.unresolved("stored_asset_pin_projection_mismatch")
		}
	}
	if exact && len(found) != len(s.pins[key]) {
		s.unresolved("stored_asset_pin_projection_mismatch")
	}
}
func selectSourceBusiness(ctx context.Context, db *sql.DB, owner string, yield func(SourceBusinessFact) error) (SourceBusinessSummary, error) {
	known, e := validateSourceDatabase(ctx, db)
	if e != nil {
		return SourceBusinessSummary{}, sourceFailure("database_schema")
	}
	s := &selector{ctx: ctx, owner: owner, index: map[string]sourceScope{}, pins: map[string]map[string]bool{}, summary: emptySourceSummary(), yield: yield}
	h := sha256.New()
	s.emitted = func(f SourceBusinessFact) { h.Write(factDigest(f)) }
	if e = s.loadIndexes(db); e != nil {
		return SourceBusinessSummary{}, sourceFailure("owner_indexes")
	}
	if e = s.loadPins(db); e != nil {
		return SourceBusinessSummary{}, sourceFailure("stored_pins")
	}
	rows, e := db.QueryContext(ctx, `SELECT name FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name!='_fpl_service_schema' ORDER BY name`)
	if e != nil {
		return SourceBusinessSummary{}, ErrSourceBusiness
	}
	names := []string{}
	for rows.Next() {
		var n string
		if rows.Scan(&n) != nil || len(names) >= 1024 {
			rows.Close()
			return SourceBusinessSummary{}, ErrSourceBusiness
		}
		names = append(names, n)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return SourceBusinessSummary{}, ErrSourceBusiness
	}
	var total int64
	for _, table := range names {
		var count int64
		if db.QueryRowContext(ctx, "SELECT count(*) FROM "+quote(table)).Scan(&count) != nil {
			return SourceBusinessSummary{}, ErrSourceBusiness
		}
		total += count
		if total > maxSourceRows {
			return SourceBusinessSummary{}, ErrSourceBusiness
		}
		if !known[table] {
			s.summary.ArchiveTables[table] = count
			continue
		}
		s.table = table
		if ownerWhere(table) == "" {
			s.unresolved("known_table_owner_unclassified")
			continue
		}
		if e = s.scan(db); e != nil {
			return SourceBusinessSummary{}, sourceFailure("scan_" + table)
		}
	}
	sort.Strings(s.summary.Unresolved)
	s.summary.DatabaseReferencesComplete = len(s.summary.Unresolved) == 0
	s.summary.SHA256 = hex.EncodeToString(h.Sum(nil))
	return s.summary, nil
}
func (s *selector) scan(db *sql.DB) error {
	rows, e := db.QueryContext(s.ctx, "PRAGMA table_info("+quote(s.table)+")")
	if e != nil {
		return ErrSourceBusiness
	}
	names := []string{}
	for rows.Next() {
		var cid, nn, pk int
		var name, kind string
		var def any
		if rows.Scan(&cid, &name, &kind, &nn, &def, &pk) != nil {
			rows.Close()
			return ErrSourceBusiness
		}
		names = append(names, name)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return ErrSourceBusiness
	}
	checks, sizes := []string{}, []string{}
	for _, name := range names {
		checks = append(checks, "length(CAST("+quote(name)+" AS BLOB))>16777216")
		sizes = append(sizes, "coalesce(length(CAST("+quote(name)+" AS BLOB)),0)")
	}
	checks = append(checks, "("+strings.Join(sizes, "+")+")>33554432")
	where := ownerWhere(s.table)
	var bad int
	if db.QueryRowContext(s.ctx, "SELECT EXISTS(SELECT 1 FROM "+quote(s.table)+" WHERE "+where+" AND ("+strings.Join(checks, " OR ")+"))", s.owner).Scan(&bad) != nil || bad != 0 {
		return ErrSourceBusiness
	}
	order := "rowid"
	if s.table == "thought_data_changes" {
		order = "note_id,revision,id"
	}
	rows, e = db.QueryContext(s.ctx, "SELECT * FROM "+quote(s.table)+" WHERE "+where+" ORDER BY "+order, s.owner)
	if e != nil {
		return ErrSourceBusiness
	}
	defer rows.Close()
	for rows.Next() {
		values := make([]any, len(names))
		ptr := make([]any, len(names))
		for i := range values {
			ptr[i] = &values[i]
		}
		if rows.Scan(ptr...) != nil {
			return ErrSourceBusiness
		}
		row := map[string]any{}
		for i, name := range names {
			row[name] = values[i]
		}
		s.summary.Rows[s.table]++
		if e = s.row(row); e != nil {
			return e
		}
	}
	if rows.Err() != nil {
		return ErrSourceBusiness
	}
	return nil
}
