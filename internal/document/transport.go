package document

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

func NormalizeTransport(name string, raw []byte) (json.RawMessage, error) {
	return contracts.NormalizePython(name, raw)
}
func ParseDirectoryNote(raw []byte, knowledge string) (NoteInput, error) {
	normalized, err := contracts.NormalizePython("KnowledgeNoteCreate", raw)
	if err != nil {
		return NoteInput{}, err
	}
	var input struct {
		Kind     string           `json:"kind"`
		Title    string           `json:"title"`
		Parent   *string          `json:"parent_id"`
		Expected jsonio.Integer64 `json:"expected_revision"`
	}
	if json.Unmarshal(normalized, &input) != nil {
		return NoteInput{}, bad("新建文档请求无效")
	}
	candidate, err := json.Marshal(map[string]any{"kind": input.Kind, "title": input.Title, "parent_id": input.Parent, "knowledge_base_id": knowledge, "expected_knowledge_revision": input.Expected})
	if err != nil {
		return NoteInput{}, err
	}
	return ParseNote("ThoughtNoteCreate", candidate)
}

type MoveInput struct {
	Expected jsonio.Integer64 `json:"expected_revision"`
	Item     string           `json:"item_id"`
	Parent   *string          `json:"parent_id"`
	Before   *string          `json:"before_id"`
}

func ParseMove(raw []byte) (MoveInput, error) {
	var result MoveInput
	normalized, err := contracts.NormalizePython("ThoughtMoveIn", raw)
	if err != nil {
		return result, err
	}
	if json.Unmarshal(normalized, &result) != nil {
		return result, bad("目录移动请求无效")
	}
	return result, nil
}
