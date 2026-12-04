package multitable

import (
	"encoding/json"
	"os"
	"testing"
)

func TestRemapMatchesProviderPureArchiveOracle(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-remap.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name                   string
		Input, Expected        json.RawMessage
		Mapping, Notes, Assets map[string]string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			state, err := DecodeSnapshot(c.Input)
			if err != nil {
				t.Fatal(err)
			}
			before, _ := json.Marshal(state)
			result, err := state.Remap(c.Mapping, c.Notes, c.Assets)
			if err != nil {
				t.Fatal(err)
			}
			if !Equal(result, c.Expected) {
				t.Fatalf("remapped state differs: %+v expected %s", result, c.Expected)
			}
			after, _ := json.Marshal(state)
			if string(after) != string(before) {
				t.Fatal("mutated caller-owned state")
			}
			if _, err := state.Remap(map[string]string{}, c.Notes, c.Assets); err == nil {
				t.Fatal("incomplete entity mapping accepted")
			}
		})
	}
}
