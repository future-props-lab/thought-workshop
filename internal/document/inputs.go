package document

import (
	"encoding/json"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"unicode/utf8"
)

type NoteInput struct {
	Kind, Title, KnowledgeBaseID string
	ParentID                     *string
	SchemaVersion                int
	Document                     Document
	Tags                         []string
	Pinned, Favorite             bool
	Expected, ExpectedKnowledge  *int64
}

func ParseNote(name string, raw []byte) (NoteInput, error) {
	var result NoteInput
	normalized, err := contracts.NormalizePython(name, raw)
	if err != nil {
		return result, err
	}
	var wire struct {
		Kind              string            `json:"kind"`
		Title             string            `json:"title"`
		KnowledgeBaseID   string            `json:"knowledge_base_id"`
		ParentID          *string           `json:"parent_id"`
		SchemaVersion     int               `json:"schema_version"`
		Document          json.RawMessage   `json:"document"`
		Tags              []string          `json:"tags"`
		Pinned            bool              `json:"pinned"`
		Favorite          bool              `json:"favorite"`
		Expected          *jsonio.Integer64 `json:"expected_revision"`
		ExpectedKnowledge *jsonio.Integer64 `json:"expected_knowledge_revision"`
	}
	if err := json.Unmarshal(normalized, &wire); err != nil {
		return result, bad("笔记请求无效")
	}
	doc, err := Normalize(wire.Document)
	if err != nil {
		return result, err
	}
	title := textutil.Trim(wire.Title)
	if title == "" {
		title = "未命名笔记"
	}
	tags := []string{}
	seen := map[string]bool{}
	for _, value := range wire.Tags {
		tag := textutil.Trim(value)
		if tag == "" || seen[tag] {
			continue
		}
		if utf8.RuneCountInString(tag) > 40 {
			return result, bad("标签不能超过 40 字")
		}
		tags = append(tags, tag)
		seen[tag] = true
	}
	result = NoteInput{Kind: wire.Kind, Title: title, KnowledgeBaseID: wire.KnowledgeBaseID, ParentID: wire.ParentID, SchemaVersion: wire.SchemaVersion, Document: doc, Tags: tags, Pinned: wire.Pinned, Favorite: wire.Favorite}
	if wire.Expected != nil {
		value := int64(*wire.Expected)
		result.Expected = &value
	}
	if wire.ExpectedKnowledge != nil {
		value := int64(*wire.ExpectedKnowledge)
		result.ExpectedKnowledge = &value
	}
	return result, nil
}

type KnowledgeInput struct {
	Title       string            `json:"title"`
	Description string            `json:"description"`
	CoverID     *string           `json:"cover_asset_id"`
	Expected    *jsonio.Integer64 `json:"expected_revision,omitempty"`
}

func ParseKnowledge(raw []byte, updating bool) (KnowledgeInput, error) {
	var result KnowledgeInput
	name := "KnowledgeBaseIn"
	if updating {
		name = "KnowledgeBasePut"
	}
	normalized, err := contracts.NormalizePython(name, raw)
	if err != nil {
		return result, err
	}
	if json.Unmarshal(normalized, &result) != nil {
		return result, bad("知识库请求无效")
	}
	result.Title = textutil.Trim(result.Title)
	if result.Title == "" {
		return result, bad("名称不能为空")
	}
	return result, nil
}
