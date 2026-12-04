package multitable

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func jsonEqual(t *testing.T, actual any, expected []byte) {
	t.Helper()
	raw, err := json.Marshal(actual)
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	if json.Unmarshal(raw, &a) != nil || json.Unmarshal(expected, &b) != nil {
		t.Fatal("invalid fixture JSON")
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatal("provider semantic contract differs", string(raw), string(expected))
	}
}
func TestTypedCellsTablesAndConversionsMatchPython(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-validation.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct {
		Cells []struct {
			Name                   string
			Field, Value, Expected json.RawMessage
			Convert, Valid         bool
		}
		Snapshots []struct {
			Name            string
			Input, Expected json.RawMessage
			Valid           bool
		}
		Conversions []struct {
			Name                                                             string
			Previous, Table, Records, ExpectedTable, ExpectedRecords, Errors json.RawMessage
			Valid                                                            bool
		}
	}
	// Snake-case oracle outputs are mapped explicitly below.
	var wire struct {
		Cells       json.RawMessage `json:"cells"`
		Snapshots   json.RawMessage `json:"snapshots"`
		Conversions []struct {
			Name                     string
			Previous, Table, Records json.RawMessage
			ExpectedTable            json.RawMessage `json:"expected_table"`
			ExpectedRecords          json.RawMessage `json:"expected_records"`
			Errors                   json.RawMessage
			Valid                    bool
		} `json:"conversions"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(wire.Cells, &fixtures.Cells)
	json.Unmarshal(wire.Snapshots, &fixtures.Snapshots)
	for _, fixture := range fixtures.Cells {
		t.Run(fixture.Name, func(t *testing.T) {
			field, err := normalize[Field]("FieldSpec", fixture.Field)
			if err != nil {
				t.Fatal(err)
			}
			var value any
			decoder := json.NewDecoder(bytes.NewReader(fixture.Value))
			decoder.UseNumber()
			if err := decoder.Decode(&value); err != nil {
				t.Fatal(err)
			}
			result, err := Cell(field, value, fixture.Convert)
			if !fixture.Valid {
				if err == nil {
					t.Fatal("invalid cell accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			jsonEqual(t, result, fixture.Expected)
		})
	}
	for _, fixture := range fixtures.Snapshots {
		t.Run(fixture.Name, func(t *testing.T) {
			state, err := DecodeSnapshot(fixture.Input)
			if err == nil {
				err = Validate(&state)
			}
			if !fixture.Valid {
				if err == nil {
					t.Fatal("invalid snapshot accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			jsonEqual(t, state, fixture.Expected)
		})
	}
	for _, fixture := range wire.Conversions {
		t.Run(fixture.Name, func(t *testing.T) {
			previous, err := DecodeTable(fixture.Previous)
			if err != nil {
				t.Fatal(err)
			}
			table, err := DecodeTable(fixture.Table)
			if err != nil {
				t.Fatal(err)
			}
			records, err := decode[[]Record](fixture.Records)
			if err != nil {
				t.Fatal(err)
			}
			err = ValidateTable(&table, &previous)
			if !fixture.Valid {
				if err == nil {
					t.Fatal("unsafe conversion accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			errors := ConvertRecords(table, records, &previous)
			jsonEqual(t, table, fixture.ExpectedTable)
			jsonEqual(t, records, fixture.ExpectedRecords)
			jsonEqual(t, errors, fixture.Errors)
		})
	}
}
