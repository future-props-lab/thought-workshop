package multitable

import (
	"bytes"
	"encoding/json"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

func Equal(left, right any) bool {
	tree := func(value any) (any, bool) {
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, false
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		var result any
		err = decoder.Decode(&result)
		return result, err == nil
	}
	a, ok := tree(left)
	if !ok {
		return false
	}
	b, ok := tree(right)
	if !ok {
		return false
	}
	var same func(any, any) bool
	same = func(a, b any) bool {
		numeric := func(value any) (*big.Rat, bool) {
			if number, ok := value.(json.Number); ok {
				// Comparisons must not allocate enormous powers for an untrusted
				// JSON exponent before cell validation rejects non-finite values.
				if len(number) > 1024 {
					return nil, false
				}
				if i := strings.IndexAny(string(number), "eE"); i >= 0 {
					exponent, err := strconv.ParseInt(string(number)[i+1:], 10, 32)
					if err != nil || exponent < -4096 || exponent > 4096 {
						return nil, false
					}
				}
				return new(big.Rat).SetString(string(number))
			}
			if boolean, ok := value.(bool); ok {
				if boolean {
					return big.NewRat(1, 1), true
				}
				return big.NewRat(0, 1), true
			}
			return nil, false
		}
		if first, ok := numeric(a); ok {
			if second, ok := numeric(b); ok {
				return first.Cmp(second) == 0
			}
		}
		switch first := a.(type) {
		case map[string]any:
			second, ok := b.(map[string]any)
			if !ok || len(first) != len(second) {
				return false
			}
			for key, value := range first {
				other, found := second[key]
				if !found || !same(value, other) {
					return false
				}
			}
			return true
		case []any:
			second, ok := b.([]any)
			if !ok || len(first) != len(second) {
				return false
			}
			for i, value := range first {
				if !same(value, second[i]) {
					return false
				}
			}
			return true
		}
		return reflect.DeepEqual(a, b)
	}
	return same(a, b)
}

type Change struct {
	Key    string          `json:"key"`
	Before json.RawMessage `json:"before"`
	After  json.RawMessage `json:"after"`
}

func Entities(state Snapshot) (map[string]json.RawMessage, error) {
	result := map[string]json.RawMessage{}
	for _, table := range state.Tables {
		raw, err := json.Marshal(table)
		if err != nil {
			return nil, err
		}
		result["table:"+table.ID] = raw
		for _, record := range state.Records[table.ID] {
			raw, err := json.Marshal(record)
			if err != nil {
				return nil, err
			}
			result["record:"+table.ID+":"+record.ID] = raw
		}
	}
	return result, nil
}
func Changes(before, after Snapshot) ([]Change, error) {
	old, err := Entities(before)
	if err != nil {
		return nil, err
	}
	current, err := Entities(after)
	if err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	for key := range old {
		keys[key] = true
	}
	for key := range current {
		keys[key] = true
	}
	ordered := make([]string, 0, len(keys))
	for key := range keys {
		ordered = append(ordered, key)
	}
	slices.Sort(ordered)
	changes := []Change{}
	for _, key := range ordered {
		a, aFound := old[key]
		b, bFound := current[key]
		if aFound != bFound || !Equal(a, b) {
			changes = append(changes, Change{Key: key, Before: a, After: b})
		}
	}
	return changes, nil
}
func FromEntities(values map[string]json.RawMessage) (Snapshot, error) {
	result := Snapshot{Tables: []Table{}, Records: map[string][]Record{}}
	for key, raw := range values {
		if strings.HasPrefix(key, "table:") {
			table, err := DecodeTable(raw)
			if err != nil {
				return result, err
			}
			result.Tables = append(result.Tables, table)
		}
	}
	slices.SortFunc(result.Tables, func(a, b Table) int {
		if a.Position < b.Position {
			return -1
		}
		if a.Position > b.Position {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	for _, table := range result.Tables {
		records := []Record{}
		for key, raw := range values {
			if strings.HasPrefix(key, "record:"+table.ID+":") {
				record, err := normalize[Record]("RecordSpec", raw)
				if err != nil {
					return result, err
				}
				records = append(records, record)
			}
		}
		slices.SortFunc(records, func(a, b Record) int {
			if a.Position < b.Position {
				return -1
			}
			if a.Position > b.Position {
				return 1
			}
			return strings.Compare(a.ID, b.ID)
		})
		result.Records[table.ID] = records
	}
	return result, nil
}
func (state Snapshot) AssetIDs() []string  { return state.refs("attachment", false) }
func (state Snapshot) NoteIDs() []string   { return state.refs("note", false) }
func (state Snapshot) PeopleIDs() []string { return state.refs("person", true) }
func (state Snapshot) refs(kind string, defaults bool) []string {
	found := map[string]bool{}
	for _, table := range state.Tables {
		for _, field := range table.Fields {
			if field.Type != kind {
				continue
			}
			if defaults && field.Config.Defaults != nil {
				for _, id := range *field.Config.Defaults {
					found[id] = true
				}
			}
			for _, record := range state.Records[table.ID] {
				value := record.Values[field.ID]
				if kind == "person" {
					if text, ok := value.(string); ok {
						found[text] = true
						continue
					}
				}
				if values, ok := stringsValue(value); ok {
					for _, id := range values {
						found[id] = true
					}
				}
			}
		}
	}
	result := make([]string, 0, len(found))
	for id := range found {
		result = append(result, id)
	}
	slices.Sort(result)
	return result
}

type ApplyOptions struct{ AllowedAssets, AllowedNotes map[string]bool }
type Applied struct {
	State   Snapshot
	Changed map[string][]Record
}

func (state Snapshot) Apply(batch Batch, options ApplyOptions) (Applied, error) {
	var result Applied
	after, err := state.Clone()
	if err != nil {
		return result, err
	}
	result.Changed = map[string][]Record{}
	// Detach caller-owned operation maps before field normalization or conversion.
	raw, err := json.Marshal(batch)
	if err != nil {
		return result, err
	}
	batch, err = decode[Batch](raw)
	if err != nil {
		return result, err
	}
	if after.Records == nil {
		after.Records = map[string][]Record{}
	}
	for _, operation := range batch.Operations {
		if operation.Op == "table.put" {
			if operation.Table == nil {
				return result, invalid("invalid_table", "需要完整的数据表定义")
			}
			table := *operation.Table
			previous, found := after.Table(table.ID)
			var old *Table
			if found {
				old = &previous
			}
			if err := ValidateTable(&table, old); err != nil {
				return result, err
			}
			records := after.Records[table.ID]
			if records == nil {
				records = []Record{}
			}
			errors := ConvertRecords(table, records, old)
			if len(errors) > 0 {
				return result, invalid("conversion_failed", "字段转换失败："+errors[0].Message)
			}
			tables := []Table{}
			for _, current := range after.Tables {
				if current.ID != table.ID {
					tables = append(tables, current)
				}
			}
			after.Tables = append(tables, table)
			after.Records[table.ID] = records
			continue
		}
		table, found := after.Table(operation.TableID)
		if !found {
			return result, fault.New(404, "not_found", "数据表不存在")
		}
		switch operation.Op {
		case "table.delete":
			tables := []Table{}
			for _, current := range after.Tables {
				if current.ID != table.ID {
					tables = append(tables, current)
				}
			}
			after.Tables = tables
			delete(after.Records, table.ID)
		case "records.put":
			records := after.Records[table.ID]
			indices := map[string]int{}
			for i, record := range records {
				indices[record.ID] = i
			}
			for _, record := range operation.Records {
				// The response retains submitted values while the persisted copy is
				// normalized independently by Validate below.
				raw, err := json.Marshal(record)
				if err != nil {
					return result, err
				}
				record, err = decode[Record](raw)
				if err != nil {
					return result, err
				}
				if index, found := indices[record.ID]; found {
					records[index] = record
				} else {
					indices[record.ID] = len(records)
					records = append(records, record)
				}
			}
			after.Records[table.ID] = records
			result.Changed[table.ID] = append(result.Changed[table.ID], operation.Records...)
		case "records.delete":
			removed := map[string]bool{}
			for _, id := range operation.IDs {
				removed[id] = true
			}
			records := []Record{}
			for _, record := range after.Records[table.ID] {
				if !removed[record.ID] {
					records = append(records, record)
				}
			}
			after.Records[table.ID] = records
		default:
			return result, invalid("invalid_table", "不支持的表格操作")
		}
	}
	if options.AllowedAssets != nil {
		for _, id := range after.AssetIDs() {
			if !options.AllowedAssets[id] {
				return result, fault.New(404, "not_found", "附件不可访问")
			}
		}
	}
	if options.AllowedNotes != nil {
		prior := state.NoteIDs()
		for _, id := range after.NoteIDs() {
			if !slices.Contains(prior, id) && !options.AllowedNotes[id] {
				return result, fault.New(404, "not_found", "引用文档不可访问")
			}
		}
	}
	if err := Validate(&after); err != nil {
		return result, err
	}
	result.State = after
	return result, nil
}
