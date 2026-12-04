package document

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestContentOperationsAndReceiptFingerprintsMatchPython(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-operations.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name                      string
		Document, Batch, Expected json.RawMessage
		Valid                     bool
		Fingerprint               string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range cases {
		t.Run(fixture.Name, func(t *testing.T) {
			doc, err := Normalize(fixture.Document)
			if err != nil {
				t.Fatal(err)
			}
			original, _ := doc.JSON()
			batch, err := ParseBatch(fixture.Batch)
			if err != nil {
				t.Fatal(err)
			}
			hash, err := batch.Fingerprint()
			if err != nil || hash != fixture.Fingerprint {
				t.Fatal("historical receipt fingerprint changed", hash, fixture.Fingerprint, err)
			}
			candidate, err := doc.Apply(batch)
			if fixture.Valid {
				if err != nil {
					t.Fatal(err)
				}
				actual, _ := candidate.JSON()
				var a, b any
				json.Unmarshal(actual, &a)
				json.Unmarshal(fixture.Expected, &b)
				if !reflect.DeepEqual(a, b) {
					t.Fatal("content transform changed")
				}
			} else if err == nil {
				t.Fatal("unsafe edit accepted")
			}
			after, _ := doc.JSON()
			if string(original) != string(after) {
				t.Fatal("original document mutated")
			}
			unchanged, _ := batch.Fingerprint()
			if unchanged != hash {
				t.Fatal("operation payload mutated during transform")
			}
		})
	}
}
func TestNoteInputPreservesDefaultsAndNormalizesPythonWhitespaceTags(t *testing.T) {
	input, err := ParseNote("ThoughtNoteCreate", []byte(`{"knowledge_base_id":"library","expected_knowledge_revision":0.0,"title":"  ","tags":["  A  ","A","　B　"," "]}`))
	if err != nil {
		t.Fatal(err)
	}
	if input.Title != "未命名笔记" || input.Kind != "note" || input.SchemaVersion != 2 || input.ExpectedKnowledge == nil || *input.ExpectedKnowledge != 0 || !reflect.DeepEqual(input.Tags, []string{"A", "B"}) {
		t.Fatal("source input defaults changed", input)
	}
	if _, err := ParseNote("ThoughtNoteIn", []byte(`{"knowledge_base_id":"library","document":{"type":"doc","content":[]}}`)); err == nil {
		t.Fatal("malformed document accepted by transport")
	}
	if _, err := ParseKnowledge([]byte(`{"title":"  ","description":""}`), false); err == nil {
		t.Fatal("blank library title accepted")
	}
}
