package document

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
)

func TestRichTextCanvasAndAssetProjectionsMatchArchivedValidator(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-documents.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name          string
		Document      json.RawMessage
		Valid         bool
		Text          string
		Images, Files []string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range cases {
		t.Run(fixture.Name, func(t *testing.T) {
			doc, err := Normalize(fixture.Document)
			if !fixture.Valid {
				if err == nil {
					t.Fatal("invalid content accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if doc.Text() != fixture.Text {
				t.Fatal("search text projection changed", doc.Text(), fixture.Text)
			}
			images, attachments := doc.Files()
			files := slices.Clone(images)
			for _, id := range attachments {
				if !slices.Contains(files, id) {
					files = append(files, id)
				}
			}
			slices.Sort(files)
			if !reflect.DeepEqual(images, fixture.Images) || !reflect.DeepEqual(files, fixture.Files) {
				t.Fatal("asset projection changed", images, files)
			}
			saved, err := doc.JSON()
			if err != nil {
				t.Fatal(err)
			}
			var before, after any
			json.Unmarshal(fixture.Document, &before)
			json.Unmarshal(saved, &after)
			if !reflect.DeepEqual(before, after) {
				t.Fatal("validation rewrote saved content")
			}
		})
	}
}
