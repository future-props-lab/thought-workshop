package document

import (
	"bytes"
	"testing"
)

func TestPortableImportKeepsValidEmptyNavigationPlaceholders(t *testing.T) {
	raw := []byte(`{"type":"doc","content":[{"type":"documentCard"},{"type":"multitableView"}]}`)
	doc, err := Normalize(raw)
	if err != nil {
		t.Fatal(err)
	}
	result, warnings, err := doc.RemapImport(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	before, err := doc.JSON()
	if err != nil {
		t.Fatal(err)
	}
	after, err := result.JSON()
	if err != nil || !bytes.Equal(before, after) || len(warnings) != 0 {
		t.Fatal("empty placeholders were changed", err)
	}
}
