package document

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestStoredDocumentKeepsOpaqueHistoricalContentButCannotBeSubmitted(t *testing.T) {
	raw := []byte(`{"type":"doc","historical":{"precise":9007199254740993,"empty":null},"content":[{"type":"futureWidget","attrs":{"privateExtension":"保留"},"content":[{"type":"text","text":"原文"}]}]}`)
	doc, err := ReadStored(raw)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := doc.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		t.Fatal(err)
	}
	if value["historical"].(map[string]any)["precise"] != json.Number("9007199254740993") || doc.Text() != "原文" {
		t.Fatalf("historical values changed: %s", encoded)
	}
	if _, err := Normalize(encoded); err == nil {
		t.Fatal("unknown historical content accepted as an edit")
	}
}

func TestStoredDocumentRejectsNonObjectsTrailingJSONAndExcessiveNesting(t *testing.T) {
	for _, raw := range []string{"null", "[]", "{} {}", "{", `{"x":` + strings.Repeat("[", 129) + "0" + strings.Repeat("]", 129) + "}"} {
		if _, err := ReadStored([]byte(raw)); err == nil {
			t.Fatalf("accepted malformed document %q", raw[:min(len(raw), 24)])
		}
	}
}
