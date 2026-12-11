// Package knowledgetools owns the personal and reusable knowledge contracts.
package knowledgetools

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"slices"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/contract"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/textutil"
	"github.com/future-props-lab/thought-workshop/internal/document"
	"github.com/future-props-lab/thought-workshop/internal/multitable"
)

//go:embed schema.json
var schema []byte
var contracts = func() *contract.Bundle {
	bundle, err := contract.New(schema)
	if err != nil {
		panic(err)
	}
	return bundle
}()

func NormalizeTransport(name string, raw []byte) (json.RawMessage, error) {
	return contracts.NormalizePython(name, raw)
}

type Criteria struct {
	Query     string  `json:"query"`
	Knowledge *string `json:"knowledge_base_id"`
	Tag       string  `json:"tag"`
	Favorite  bool    `json:"favorite"`
	TitleOnly bool    `json:"title_only"`
}
type CheckpointInput struct {
	Name     string           `json:"name"`
	History  string           `json:"history_id"`
	Expected jsonio.Integer64 `json:"expected_note_revision"`
}
type CheckpointRename struct {
	Name     string           `json:"name"`
	Expected jsonio.Integer64 `json:"expected_revision"`
}
type FilterInput struct {
	Name     string            `json:"name"`
	Criteria Criteria          `json:"criteria"`
	Expected *jsonio.Integer64 `json:"expected_revision,omitempty"`
}
type ReadingPosition struct {
	Revision  *jsonio.Integer64 `json:"note_revision"`
	Paragraph string            `json:"paragraph"`
	Ratio     float64           `json:"ratio"`
}
type ReadingInput struct {
	Resource string          `json:"resource_id"`
	Title    string          `json:"title"`
	Position ReadingPosition `json:"position"`
}

func normalize[T any](name string, raw []byte) (T, error) {
	var result T
	if len(raw) > 32<<20 {
		return result, fault.New(413, "capacity", "请求超过大小限制")
	}
	raw, err := contracts.NormalizePython(name, raw)
	if err != nil {
		return result, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return result, fault.New(422, "validation_error", "知识工具请求无效")
	}
	return result, nil
}
func name(value string) (string, error) {
	value = textutil.Trim(value)
	if value == "" {
		return "", fault.New(422, "validation_error", "名称不能为空")
	}
	return value, nil
}
func DecodeCriteria(raw []byte) (Criteria, error) { return normalize[Criteria]("SearchCriteria", raw) }
func DecodeCheckpoint(raw []byte) (CheckpointInput, error) {
	v, err := normalize[CheckpointInput]("CheckpointIn", raw)
	if err == nil {
		v.Name, err = name(v.Name)
	}
	return v, err
}
func DecodeCheckpointRename(raw []byte) (CheckpointRename, error) {
	v, err := normalize[CheckpointRename]("CheckpointPut", raw)
	if err == nil {
		v.Name, err = name(v.Name)
	}
	return v, err
}
func DecodeFilter(raw []byte, put bool) (FilterInput, error) {
	model := "SavedFilterIn"
	if put {
		model = "SavedFilterPut"
	}
	v, err := normalize[FilterInput](model, raw)
	if err == nil {
		v.Name, err = name(v.Name)
	}
	return v, err
}
func DecodeReading(raw []byte) (ReadingInput, error) {
	return normalize[ReadingInput]("ReadingIn", raw)
}
func DecodeResolve(raw []byte) ([]string, error) {
	v, err := normalize[struct {
		IDs []string `json:"ids"`
	}]("ResolveReferences", raw)
	return v.IDs, err
}

type TemplateInput struct {
	Name        string               `json:"name"`
	Description string               `json:"description"`
	Kind        string               `json:"kind"`
	Schema      int                  `json:"schema_version"`
	Tags        []string             `json:"tags"`
	Document    json.RawMessage      `json:"document"`
	Multitable  *multitable.Snapshot `json:"multitable"`
	Expected    *jsonio.Integer64    `json:"expected_revision,omitempty"`
}

func DecodeTemplate(raw []byte, put bool) (TemplateInput, error) {
	model := "TemplateIn"
	if put {
		model = "TemplatePut"
	}
	v, err := normalize[TemplateInput](model, raw)
	if err != nil {
		return v, err
	}
	v.Name, err = name(v.Name)
	if err != nil {
		return v, err
	}
	doc, err := document.Normalize(v.Document)
	if err != nil {
		return v, err
	}
	v.Document, err = doc.JSON()
	if err != nil {
		return v, err
	}
	if (v.Kind == "multitable") != (v.Multitable != nil) {
		return v, fault.New(422, "validation_error", "多维表格模板必须包含完整表格快照")
	}
	if v.Multitable != nil {
		if err := multitable.Validate(v.Multitable); err != nil {
			return v, err
		}
	}
	tags := []string{}
	for _, tag := range v.Tags {
		if utf8.RuneCountInString(tag) > 40 {
			return v, fault.New(422, "validation_error", "标签不能超过 40 字")
		}
		tag = textutil.Trim(tag)
		if tag != "" && !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	v.Tags = tags
	return v, nil
}

type TemplateApply struct {
	Expected          jsonio.Integer64 `json:"expected_revision"`
	Knowledge         string           `json:"knowledge_base_id"`
	Parent            *string          `json:"parent_id"`
	Title             string           `json:"title"`
	KnowledgeRevision jsonio.Integer64 `json:"expected_knowledge_revision"`
}

func DecodeTemplateApply(raw []byte) (TemplateApply, error) {
	return normalize[TemplateApply]("TemplateApply", raw)
}

type DuplicateInput struct {
	Knowledge         string                      `json:"knowledge_base_id"`
	Parent            *string                     `json:"parent_id"`
	Subtree           bool                        `json:"subtree"`
	SourceRevision    jsonio.Integer64            `json:"source_knowledge_revision"`
	KnowledgeRevision jsonio.Integer64            `json:"expected_knowledge_revision"`
	Revisions         map[string]jsonio.Integer64 `json:"expected_revisions"`
}

func DecodeDuplicate(raw []byte) (DuplicateInput, error) {
	return normalize[DuplicateInput]("DuplicateIn", raw)
}
