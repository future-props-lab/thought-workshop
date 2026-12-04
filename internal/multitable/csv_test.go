package multitable

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestCSVMatchesPythonStrictDialectAndTypedPreview(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-csv.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name            string
		Input, Expected json.RawMessage
		Valid           bool
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			source, err := DecodeCSVSource(c.Input)
			var result CSVPreview
			if err == nil {
				result, err = PreviewCSV(source)
			}
			if c.Valid != (err == nil) {
				t.Fatalf("valid=%v,err=%v", c.Valid, err)
			}
			if err == nil && !Equal(result, c.Expected) {
				t.Fatalf("got %+v expected %s", result, c.Expected)
			}
		})
	}
}
func TestCSVExportPreservesNewlinesAndProtectsTextFormulas(t *testing.T) {
	table, err := DecodeTable([]byte(`{"id":"table","name":"Test","position":0,"fields":[{"id":"name","name":" Name","type":"text","position":0},{"id":"number","name":"Number","type":"number","position":1}],"views":[{"id":"grid","name":"Grid","position":0}]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := WriteCSV(table, []Record{{ID: "a", Values: map[string]any{"name": " =SUM(A1)", "number": json.Number("-2.0")}}, {ID: "b", Values: map[string]any{"name": "Line\nnext\r\nend"}}})
	if err != nil {
		t.Fatal(err)
	}
	expected := "\ufeff Name,Number\r\n' =SUM(A1),-2.0\r\n\"Line\nnext\r\nend\",\r\n"
	if string(raw) != expected {
		t.Fatalf("got %q", raw)
	}
	if !strings.Contains(string(raw), "-2.0") {
		t.Fatal("numeric value changed into text")
	}
}
