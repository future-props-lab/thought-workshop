package multitable

import (
	"encoding/json"
	"os"
	"testing"
)

func TestPythonEditOracle(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-edit.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name                                     string
		Input, Batch, Expected, Changed, Changes json.RawMessage
		Valid                                    bool
		AllowedAssets, AllowedNotes              []string `json:"-"`
	}
	// Explicit fields below distinguish an absent allowlist from an empty one.
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			state, err := DecodeSnapshot(c.Input)
			if err != nil {
				t.Fatal(err)
			}
			batch, err := DecodeBatch(c.Batch)
			if err != nil {
				t.Fatal(err)
			}
			original, _ := json.Marshal(batch)
			before, _ := json.Marshal(state)
			options := ApplyOptions{}
			for key, dest := range map[string]*map[string]bool{"allowed_assets": &options.AllowedAssets, "allowed_notes": &options.AllowedNotes} {
				if value, ok := rows[i][key]; ok {
					var ids []string
					if err := json.Unmarshal(value, &ids); err != nil {
						t.Fatal(err)
					}
					*dest = map[string]bool{}
					for _, id := range ids {
						(*dest)[id] = true
					}
				}
			}
			got, err := state.Apply(batch, options)
			if c.Valid != (err == nil) {
				t.Fatalf("valid=%v, error=%v", c.Valid, err)
			}
			now, _ := json.Marshal(batch)
			after, _ := json.Marshal(state)
			if string(original) != string(now) || string(before) != string(after) {
				t.Fatal("mutated caller inputs")
			}
			if err != nil {
				return
			}
			if !Equal(got.State, c.Expected) {
				t.Fatalf("state mismatch: %+v", got.State)
			}
			if !Equal(got.Changed, c.Changed) {
				t.Fatalf("response mismatch: %+v expected %s", got.Changed, c.Changed)
			}
			changes, err := Changes(state, got.State)
			if err != nil {
				t.Fatal(err)
			}
			if !Equal(changes, c.Changes) {
				t.Fatalf("delta mismatch: %+v", changes)
			}
			entities, err := Entities(got.State)
			if err != nil {
				t.Fatal(err)
			}
			reconstructed, err := FromEntities(entities)
			if err != nil {
				t.Fatal(err)
			}
			rebuilt, err := Entities(reconstructed)
			if err != nil || !Equal(entities, rebuilt) {
				t.Fatal("history entity roundtrip failed", err)
			}
		})
	}
}
