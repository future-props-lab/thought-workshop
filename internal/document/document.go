// Package document owns Thought's editable rich text and canvas contract in Go.
package document

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"io"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/contract"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/urltext"
)

//go:embed schema.json
var schema []byte

//go:embed rules.json
var facts []byte
var contracts = func() *contract.Bundle {
	bundle, err := contract.New(schema)
	if err != nil {
		panic(err)
	}
	return bundle
}()
var rules = func() struct {
	Nodes       []string            `json:"NODES"`
	Marks       []string            `json:"MARKS"`
	Inline      []string            `json:"INLINE"`
	Attrs       map[string][]string `json:"ATTRS"`
	Children    map[string][]string `json:"CHILDREN"`
	CanvasKinds []string            `json:"CANVAS_KINDS"`
	CanvasIcons []string            `json:"CANVAS_ICONS"`
} {
	var result struct {
		Nodes       []string            `json:"NODES"`
		Marks       []string            `json:"MARKS"`
		Inline      []string            `json:"INLINE"`
		Attrs       map[string][]string `json:"ATTRS"`
		Children    map[string][]string `json:"CHILDREN"`
		CanvasKinds []string            `json:"CANVAS_KINDS"`
		CanvasIcons []string            `json:"CANVAS_ICONS"`
	}
	if err := json.Unmarshal(facts, &result); err != nil {
		panic(err)
	}
	return result
}()

type Object = map[string]any
type Document struct{ Value Object }

func bad(message string) error { return fault.New(422, "invalid_document", message) }
func object(value any) Object  { result, _ := value.(map[string]any); return result }
func list(value any) []any     { result, _ := value.([]any); return result }
func text(value any) string    { result, _ := value.(string); return result }
func stringBound(value any, maximum int) bool {
	v, ok := value.(string)
	return ok && utf8.RuneCountInString(v) <= maximum
}
func boolean(value any) bool { _, ok := value.(bool); return ok }
func truth(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case json.Number:
		n, err := new(big.Rat).SetString(string(v))
		return err && n.Sign() != 0
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	return true
}
func integer(value any) (*big.Int, bool) {
	v, ok := value.(json.Number)
	if !ok || strings.ContainsAny(string(v), ".eE") {
		return nil, false
	}
	n, ok := new(big.Int).SetString(string(v), 10)
	return n, ok
}
func integerBetween(value any, minimum, maximum int64) bool {
	n, ok := integer(value)
	return ok && n.IsInt64() && n.Int64() >= minimum && n.Int64() <= maximum
}
func keysWithin(values Object, allowed ...string) bool {
	for key := range values {
		if !slices.Contains(allowed, key) {
			return false
		}
	}
	return true
}
func exactKeys(values Object, keys ...string) bool {
	return len(values) == len(keys) && keysWithin(values, keys...)
}
func fallback(values Object, key string, value any) any {
	if result, found := values[key]; found {
		return result
	}
	return value
}
func decode(raw []byte) (Object, error) {
	var value Object
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, bad("正文结构无效")
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return nil, bad("正文必须为单个 JSON 文档")
	}
	return value, nil
}

func Empty() Document {
	return Document{Value: Object{"type": "doc", "content": []any{Object{"type": "paragraph"}}}}
}
func Normalize(raw []byte) (Document, error) {
	if len(raw) > 16<<20 || !utf8.Valid(raw) {
		return Document{}, bad("笔记正文不能超过 2 MiB")
	}
	value, err := decode(raw)
	if err != nil {
		return Document{}, err
	}
	canonical, err := jsonio.PythonJSON(value)
	if err != nil {
		return Document{}, bad("正文结构无效")
	}
	if len(canonical) > 2<<20 {
		return Document{}, bad("笔记正文不能超过 2 MiB")
	}
	if err := validate(value); err != nil {
		return Document{}, err
	}
	return Document{Value: value}, nil
}
func (d Document) JSON() (json.RawMessage, error) { return jsonio.Bytes(d.Value) }
func safeLink(value string) bool {
	if officialPath.MatchString(value) {
		return true
	}
	for _, r := range value {
		if r < 32 {
			return false
		}
	}
	parsed, err := urltext.Split(value)
	return err == nil && slices.Contains([]string{"http", "https", "mailto"}, strings.ToLower(parsed.Scheme))
}

var officialPath = regexp.MustCompile(`^/apps/thought-workshop/official-knowledge-bases/[a-z0-9-]+(?:/documents/[a-z0-9-]+)?$`)
var color = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)
var fontSize = regexp.MustCompile(`^(1[0-9]|[2-6][0-9]|72)px$`)
var identifier36 = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,36}$`)
var identifier100 = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)
var officialID = regexp.MustCompile(`^[a-z0-9-]{1,100}$`)

func matches(pattern *regexp.Regexp, value any) bool {
	v, ok := value.(string)
	return ok && pattern.MatchString(v)
}

func validate(doc Object) error {
	if doc == nil || text(doc["type"]) != "doc" {
		return bad("正文必须为文档")
	}
	count := 0
	var visit func(any, int) error
	visit = func(value any, depth int) error {
		count++
		node := object(value)
		if depth > 32 || count > 20000 || node == nil {
			return bad("正文结构过于复杂")
		}
		kind, ok := node["type"].(string)
		if !ok || !slices.Contains(rules.Nodes, kind) || !keysWithin(node, "type", "attrs", "content", "marks", "text") {
			return bad("不支持的富文本节点")
		}
		attributes := fallback(node, "attrs", Object{})
		if err := validateAttrs(kind, attributes); err != nil {
			return err
		}
		if kind == "text" && (!stringBound(node["text"], 2<<20) || text(node["text"]) == "") {
			return bad("文本节点无效")
		}
		children, childOK := fallback(node, "content", []any{}).([]any)
		marks, markOK := fallback(node, "marks", []any{}).([]any)
		if !childOK || !markOK {
			return bad("正文结构无效")
		}
		if !slices.Contains(rules.Inline, kind) && len(marks) > 0 {
			return bad("文字格式只能应用于行内内容")
		}
		if _, found := node["text"]; kind != "text" && found {
			return bad("非文本节点不能包含文本属性")
		}
		if slices.Contains([]string{"doc", "blockquote", "callout", "table", "tableRow", "tableCell", "tableHeader", "bulletList", "orderedList", "taskList", "listItem", "taskItem", "detailsContent"}, kind) && len(children) == 0 {
			return bad("内容块不能为空")
		}
		if kind == "details" && (len(children) != 2 || text(object(children[0])["type"]) != "detailsSummary" || text(object(children[1])["type"]) != "detailsContent") {
			return bad("折叠段落必须包含摘要和正文")
		}
		if (kind == "listItem" || kind == "taskItem") && (len(children) == 0 || text(object(children[0])["type"]) != "paragraph") {
			return bad("列表项必须以段落开始")
		}
		for _, value := range marks {
			mark := object(value)
			markKind, ok := mark["type"].(string)
			if mark == nil || !ok || !slices.Contains(rules.Marks, markKind) || !keysWithin(mark, "type", "attrs") {
				return bad("不支持的文字格式")
			}
			if err := validateAttrs(markKind, fallback(mark, "attrs", Object{})); err != nil {
				return err
			}
		}
		for _, child := range children {
			if !slices.Contains(rules.Children[kind], text(object(child)["type"])) {
				return bad("内容块嵌套结构无效")
			}
			if kind == "codeBlock" && truth(object(child)["marks"]) {
				return bad("代码块不能包含文字格式")
			}
			if err := visit(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return visit(doc, 0)
}
