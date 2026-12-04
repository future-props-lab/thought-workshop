package document

import "unicode/utf8"

// ReadStored reads an existing document without applying today's editing
// schema. Unknown historical nodes and attributes remain available to readers
// and backups. Mutations must still pass Normalize before they are committed.
func ReadStored(raw []byte) (Document, error) {
	if len(raw) > 16<<20 || !utf8.Valid(raw) {
		return Document{}, bad("已存正文超出读取限制")
	}
	value, err := decode(raw)
	if err != nil {
		return Document{}, err
	}
	if value == nil {
		return Document{}, bad("已存正文必须为 JSON 对象")
	}
	// Bound traversal even for historical structures the editing schema does
	// not recognize. Projections recurse through document and canvas objects.
	var check func(any, int) bool
	check = func(value any, depth int) bool {
		if depth > 128 {
			return false
		}
		switch value := value.(type) {
		case map[string]any:
			for _, child := range value {
				if !check(child, depth+1) {
					return false
				}
			}
		case []any:
			for _, child := range value {
				if !check(child, depth+1) {
					return false
				}
			}
		}
		return true
	}
	if !check(value, 0) {
		return Document{}, bad("已存正文嵌套过深")
	}
	return Document{Value: value}, nil
}
