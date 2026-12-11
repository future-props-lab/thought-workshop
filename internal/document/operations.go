package document

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
	"github.com/future-props-lab/fpl-core/packages/go/toolkit/jsonio"
)

type Operation struct {
	Action string             `json:"action"`
	Path   []jsonio.Integer64 `json:"path"`
	Value  Object             `json:"value"`
	Target *jsonio.Integer64  `json:"target_index"`
	Start  jsonio.Integer64   `json:"start"`
	End    *jsonio.Integer64  `json:"end"`
	Text   string             `json:"text"`
	Marks  []Object           `json:"marks"`
}
type Batch struct {
	Expected   jsonio.Integer64 `json:"expected_revision"`
	Request    string           `json:"request_id"`
	Operations []Operation      `json:"operations"`
}

func ParseBatch(raw []byte) (Batch, error) {
	var result Batch
	normalized, err := contracts.NormalizePython("ThoughtOperationsIn", raw)
	if err != nil {
		return result, err
	}
	value, err := decode(normalized)
	if err != nil {
		return result, err
	}
	// Decode through typed integers, while opaque editor values retain the JSON
	// number representation needed by the historical receipt fingerprint.
	encoded, err := json.Marshal(value)
	if err != nil {
		return result, err
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		return result, operationError("编辑操作无效")
	}
	return result, nil
}
func (b Batch) Fingerprint() (string, error) {
	raw, err := jsonio.PythonJSON(b)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
func operationError(message string) error { return fault.New(422, "invalid_operation", message) }
func (d Document) Apply(batch Batch) (Document, error) {
	batchJSON, err := json.Marshal(batch)
	if err != nil {
		return Document{}, err
	}
	var detachedBatch Batch
	decoder := json.NewDecoder(bytes.NewReader(batchJSON))
	decoder.UseNumber()
	if err := decoder.Decode(&detachedBatch); err != nil {
		return Document{}, operationError("编辑操作无效")
	}
	batch = detachedBatch
	raw, err := d.JSON()
	if err != nil {
		return Document{}, err
	}
	root, err := decode(raw)
	if err != nil {
		return Document{}, err
	}
	if len(batch.Operations) < 1 || len(batch.Operations) > 1000 {
		return Document{}, operationError("编辑操作数量无效")
	}
	for _, op := range batch.Operations {
		if len(op.Path) == 0 || len(op.Path) > 32 {
			return Document{}, operationError("内容路径无效")
		}
		for _, index := range op.Path {
			if index < 0 {
				return Document{}, operationError("内容路径不能包含负数")
			}
		}
		node := root
		for _, index := range op.Path[:len(op.Path)-1] {
			items := list(node["content"])
			if int64(index) >= int64(len(items)) {
				return Document{}, operationError("内容路径不存在")
			}
			node = object(items[int(index)])
		}
		items := list(node["content"])
		if items == nil {
			items = []any{}
		}
		index := int64(op.Path[len(op.Path)-1])
		if op.Action == "insert" {
			if index > int64(len(items)) {
				return Document{}, operationError("插入位置超出范围")
			}
			items = append(items, nil)
			copy(items[int(index)+1:], items[int(index):])
			items[int(index)] = op.Value
			node["content"] = items
			continue
		}
		if index >= int64(len(items)) {
			return Document{}, operationError("内容路径不存在")
		}
		item := object(items[int(index)])
		switch op.Action {
		case "replace":
			items[int(index)] = op.Value
		case "remove":
			items = append(items[:int(index)], items[int(index)+1:]...)
		case "move":
			if op.Target == nil || *op.Target < 0 || int64(*op.Target) >= int64(len(items)) {
				return Document{}, operationError("移动位置超出范围")
			}
			saved := items[int(index)]
			items = append(items[:int(index)], items[int(index)+1:]...)
			target := int(*op.Target)
			items = append(items, nil)
			copy(items[target+1:], items[target:])
			items[target] = saved
		case "replace_text":
			content, ok := item["text"].(string)
			if !ok || item["type"] != "text" {
				return Document{}, operationError("replace_text 必须定位到文本节点")
			}
			runes := []rune(content)
			end := int64(len(runes))
			if op.End != nil {
				end = int64(*op.End)
			}
			start := int64(op.Start)
			if start < 0 || start > end || end > int64(len(runes)) {
				return Document{}, operationError("文本范围超出当前节点")
			}
			updated := string(runes[:int(start)]) + op.Text + string(runes[int(end):])
			if updated == "" {
				items = append(items[:int(index)], items[int(index)+1:]...)
			} else {
				item["text"] = updated
			}
		case "set_marks":
			item["marks"] = op.Marks
		case "set_attrs":
			attributes := object(item["attrs"])
			if attributes == nil {
				attributes = Object{}
			}
			for key, value := range op.Value {
				attributes[key] = value
			}
			item["attrs"] = attributes
		default:
			return Document{}, operationError("不支持的编辑操作")
		}
		node["content"] = items
	}
	raw, err = json.Marshal(root)
	if err != nil {
		return Document{}, err
	}
	return Normalize(raw)
}
