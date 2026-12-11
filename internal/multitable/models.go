// Package multitable owns the typed table editing, conversion and validation
// contract. Storage and authorization remain with the Thought service.
package multitable

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"io"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/contract"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

//go:embed schema.json
var schema []byte
var contracts = func() *contract.Bundle {
	bundle, err := contract.New(schema)
	if err != nil {
		panic(err)
	}
	return bundle
}()

type Option struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Color string `json:"color"`
}
type FieldConfig struct {
	DateFormat *string   `json:"date_format,omitempty"`
	Decimals   *int      `json:"decimal_places,omitempty"`
	Grouping   *bool     `json:"use_grouping,omitempty"`
	Multiple   *bool     `json:"allow_multiple,omitempty"`
	Defaults   *[]string `json:"default_user_ids,omitempty"`
}

func (c FieldConfig) IsMultiple() bool { return c.Multiple != nil && *c.Multiple }

type Field struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Type     string           `json:"type"`
	Position jsonio.Integer64 `json:"position"`
	Options  []Option         `json:"options"`
	Config   FieldConfig      `json:"config"`
}
type Filter struct {
	FieldID  string `json:"field_id"`
	Operator string `json:"operator"`
	Value    any    `json:"value"`
}
type Sort struct {
	FieldID   string `json:"field_id"`
	Direction string `json:"direction"`
}
type ColorRule struct {
	ID       string `json:"id"`
	FieldID  string `json:"field_id"`
	Operator string `json:"operator"`
	Value    any    `json:"value"`
	Color    string `json:"color"`
}
type ViewConfig struct {
	Filters []Filter                    `json:"filters"`
	Mode    string                      `json:"filter_mode"`
	Sorts   []Sort                      `json:"sorts"`
	Group   *string                     `json:"group_field_id"`
	Order   []string                    `json:"column_order"`
	Hidden  []string                    `json:"hidden_fields"`
	Widths  map[string]jsonio.Integer64 `json:"column_widths"`
	Stack   *string                     `json:"stack_field_id"`
	Date    *string                     `json:"date_field_id"`
	Colors  []ColorRule                 `json:"color_rules"`
}
type Group struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Fields []string `json:"field_ids"`
}
type View struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Type     string           `json:"type"`
	Position jsonio.Integer64 `json:"position"`
	Config   ViewConfig       `json:"config"`
}
type Record struct {
	ID       string           `json:"id"`
	Position jsonio.Integer64 `json:"position"`
	Values   map[string]any   `json:"values"`
}
type Table struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Position jsonio.Integer64 `json:"position"`
	Fields   []Field          `json:"fields"`
	Views    []View           `json:"views"`
	Groups   []Group          `json:"groups"`
}
type Snapshot struct {
	Tables  []Table             `json:"tables"`
	Records map[string][]Record `json:"records"`
}
type Operation struct {
	Op      string   `json:"op"`
	Table   *Table   `json:"table,omitempty"`
	TableID string   `json:"table_id,omitempty"`
	Records []Record `json:"records,omitempty"`
	IDs     []string `json:"ids,omitempty"`
}
type Batch struct {
	Expected   jsonio.Integer64 `json:"expected_revision"`
	Operations []Operation      `json:"operations"`
}
type Query struct {
	View   *string          `json:"view_id"`
	Search string           `json:"search"`
	Offset jsonio.Integer64 `json:"offset"`
	Limit  jsonio.Integer64 `json:"limit"`
}
type Structure struct {
	NoteID      string  `json:"note_id"`
	Revision    int64   `json:"revision"`
	Tables      []Table `json:"tables"`
	Role        string  `json:"role"`
	CanEdit     bool    `json:"can_edit"`
	CanManage   bool    `json:"can_manage"`
	Publication *string `json:"publication_id"`
}
type BatchOut struct {
	Structure Structure           `json:"structure"`
	Records   map[string][]Record `json:"records"`
}
type RecordPage struct {
	Revision int64             `json:"revision"`
	Items    []Record          `json:"items"`
	Total    int64             `json:"total"`
	Groups   map[string]int64  `json:"groups"`
	People   map[string]string `json:"people"`
}

func invalid(code, message string) error { return fault.New(422, code, message) }
func decode[T any](raw []byte) (T, error) {
	var result T
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	if decoder.Decode(&result) != nil {
		return result, invalid("invalid_table", "表格结构无效")
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return result, invalid("invalid_table", "表格结构无效")
	}
	return result, nil
}
func normalize[T any](name string, raw []byte) (T, error) {
	var result T
	if len(raw) > 32<<20 {
		return result, invalid("capacity", "表格请求超过大小限制")
	}
	normalized, err := contracts.NormalizePython(name, raw)
	if err != nil {
		return result, err
	}
	return decode[T](normalized)
}
func DecodeSnapshot(raw []byte) (Snapshot, error) { return normalize[Snapshot]("Snapshot", raw) }
func DecodeTable(raw []byte) (Table, error)       { return normalize[Table]("TableSpec", raw) }
func DecodeBatch(raw []byte) (Batch, error)       { return normalize[Batch]("BatchIn", raw) }
func DecodeQuery(raw []byte) (Query, error)       { return normalize[Query]("QueryIn", raw) }
func NormalizeTransport(name string, raw []byte) (json.RawMessage, error) {
	return contracts.NormalizePython(name, raw)
}
func (s Snapshot) Clone() (Snapshot, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return Snapshot{}, err
	}
	return decode[Snapshot](raw)
}
func (s Snapshot) Table(id string) (Table, bool) {
	for _, table := range s.Tables {
		if table.ID == id {
			return table, true
		}
	}
	return Table{}, false
}
