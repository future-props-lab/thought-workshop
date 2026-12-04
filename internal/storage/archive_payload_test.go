package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

func TestBackupValidationMatchesArchivedProvider(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-archives.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct {
		Cases []struct {
			Name     string          `json:"name"`
			Input    json.RawMessage `json:"input"`
			Error    bool            `json:"error"`
			Expected json.RawMessage `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range fixtures.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			sequence := 0
			payload, err := parseBackupManifestIDs(fixture.Input, func() string { sequence++; return fmt.Sprintf("00000000-0000-4000-8000-%012d", sequence) })
			if fixture.Error {
				if err == nil {
					t.Fatal("invalid archive accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			result := map[string]any{"knowledge_ids": []string{}, "note_ids": []string{}, "parents": map[string]*string{}, "asset_ids": []string{}, "history_ids": []string{}, "template_ids": []string{}, "checkpoint_ids": []string{}, "table_ids": []string{}}
			for _, row := range payload.Knowledge {
				result["knowledge_ids"] = append(result["knowledge_ids"].([]string), row.ID)
			}
			for _, row := range payload.Notes {
				result["note_ids"] = append(result["note_ids"].([]string), row.ID)
				result["parents"].(map[string]*string)[row.ID] = row.ParentID
			}
			for _, row := range payload.Assets {
				result["asset_ids"] = append(result["asset_ids"].([]string), row.ID)
			}
			for _, row := range payload.History {
				result["history_ids"] = append(result["history_ids"].([]string), row.ID)
			}
			for _, row := range payload.Templates {
				result["template_ids"] = append(result["template_ids"].([]string), row.ID)
			}
			for _, row := range payload.Checkpoints {
				result["checkpoint_ids"] = append(result["checkpoint_ids"].([]string), row.ID)
			}
			for key := range payload.Multitables {
				result["table_ids"] = append(result["table_ids"].([]string), key)
			}
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if !multitable.Equal(json.RawMessage(encoded), fixture.Expected) {
				t.Fatalf("archive identifiers or ownership changed: %s", encoded)
			}
		})
	}
}

func TestPortableReferenceRewritingMatchesArchivedProvider(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-archives.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct {
		Remaps []struct {
			Name     string            `json:"name"`
			Input    json.RawMessage   `json:"input"`
			Notes    map[string]string `json:"notes"`
			Entities map[string]string `json:"entities"`
			Assets   map[string]string `json:"assets"`
			Expected json.RawMessage   `json:"expected"`
			Warnings []string          `json:"warnings"`
		} `json:"remaps"`
	}
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range fixtures.Remaps {
		t.Run(fixture.Name, func(t *testing.T) {
			doc, err := document.Normalize(fixture.Input)
			if err != nil {
				t.Fatal(err)
			}
			before, err := doc.JSON()
			if err != nil {
				t.Fatal(err)
			}
			result, warnings, err := doc.RemapImport(fixture.Notes, fixture.Entities, fixture.Assets)
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := result.JSON()
			if err != nil {
				t.Fatal(err)
			}
			if !multitable.Equal(encoded, fixture.Expected) || !multitable.Equal(warnings, fixture.Warnings) {
				t.Fatalf("reference labels or targets changed: %s, %v", encoded, warnings)
			}
			after, err := doc.JSON()
			if err != nil || !multitable.Equal(before, after) {
				t.Fatal("remapping mutated the source document", err)
			}
		})
	}
}
