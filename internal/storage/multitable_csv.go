package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"strconv"

	"github.com/future-props-lab/fpl-core/packages/go/apphost/operations"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
	"github.com/google/uuid"
)

func (s *Store) ImportTableCSV(ctx context.Context, owner, noteID, tableID, request string, body multitable.CSVInput, author Author, lookup Members) (multitable.BatchOut, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return multitable.BatchOut{}, err
	}
	defer unlock()
	hash, err := fingerprint(map[string]any{"table_id": tableID, "body": body})
	if err != nil {
		return multitable.BatchOut{}, err
	}
	scope := operations.Scope{Owner: owner, Kind: "thought-table-csv", Resource: noteID, Request: request, Fingerprint: hash}
	if saved, found, err := replay[multitable.BatchOut](ctx, s.db, scope); found || err != nil {
		return saved, err
	}
	note, err := tableNote(ctx, s.db, owner, noteID)
	if err != nil {
		return multitable.BatchOut{}, err
	}
	if note.Revision != int64(body.Expected) {
		return multitable.BatchOut{}, tableConflict(ctx, s.db, note, int64(body.Expected))
	}
	before, err := tableSnapshot(ctx, s.db, noteID)
	if err != nil {
		return multitable.BatchOut{}, err
	}
	table, found := before.Table(tableID)
	if !found {
		return multitable.BatchOut{}, fault.New(404, "not_found", "数据表不存在")
	}
	operationsList := []multitable.Operation{}
	if body.Table != nil {
		table = *body.Table
		if table.ID != tableID {
			return multitable.BatchOut{}, fault.New(422, "invalid_csv", "CSV 数据表 ID 不匹配")
		}
		operationsList = append(operationsList, multitable.Operation{Op: "table.put", Table: &table})
	}
	values, err := multitable.CSVValues(table, body.CSVSource)
	if err != nil {
		return multitable.BatchOut{}, err
	}
	start := int64(-1)
	for _, record := range before.Records[tableID] {
		start = max(start, int64(record.Position))
	}
	if start > math.MaxInt64-int64(len(values)) {
		return multitable.BatchOut{}, fault.New(422, "capacity", "记录位置超过容量")
	}
	records := []multitable.Record{}
	for i, value := range values {
		id := uuid.NewSHA1(uuid.NameSpaceURL, []byte("thought-csv-record\x00"+owner+"\x00"+noteID+"\x00"+request+"\x00"+strconv.Itoa(i))).String()
		records = append(records, multitable.Record{ID: id, Position: jsonio.Integer64(start + int64(i) + 1), Values: value})
	}
	if len(records) > 0 {
		operationsList = append(operationsList, multitable.Operation{Op: "records.put", TableID: tableID, Records: records})
	}
	if len(operationsList) == 0 {
		return multitable.BatchOut{}, fault.New(422, "invalid_csv", "CSV 没有数据")
	}
	// Normalize through the same typed batch contract as interactive edits.
	raw, err := json.Marshal(multitable.Batch{Expected: body.Expected, Operations: operationsList})
	if err != nil {
		return multitable.BatchOut{}, err
	}
	batch, err := multitable.DecodeBatch(raw)
	if err != nil {
		return multitable.BatchOut{}, err
	}
	applied, err := before.Apply(batch, multitable.ApplyOptions{})
	if err != nil {
		return multitable.BatchOut{}, err
	}
	return s.commitTables(ctx, scope, note, before, applied.State, applied.Changed, author, lookup, true)
}

func (s *Store) ExportTableCSV(ctx context.Context, owner, noteID, tableID string, query multitable.Query) ([]byte, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tableNote(ctx, tx, owner, noteID); err != nil {
		return nil, err
	}
	state, err := tableSnapshot(ctx, tx, noteID)
	if err != nil {
		return nil, err
	}
	table, found := state.Table(tableID)
	if !found {
		return nil, fault.New(404, "not_found", "数据表不存在")
	}
	compiled, err := multitable.CompileQuery(table, query)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,position,"values" FROM thought_data_records WHERE `+compiled.Where+` ORDER BY `+compiled.Order, compiled.Args...)
	if err != nil {
		return nil, err
	}
	records := []multitable.Record{}
	for rows.Next() {
		var record multitable.Record
		var raw string
		if err := rows.Scan(&record.ID, &record.Position, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		record.Values, err = decodeValues(raw)
		if err != nil {
			rows.Close()
			return nil, err
		}
		records = append(records, record)
		if len(records) > 5000 {
			rows.Close()
			return nil, fault.New(422, "capacity", "CSV 超过 5,000 行")
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return multitable.WriteCSV(table, records)
}
