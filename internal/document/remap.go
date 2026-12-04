package document

// RemapReferences returns a detached document for an explicit same-account
// copy. References outside the copied set keep their existing IDs.
func (doc Document) RemapReferences(notes, entities map[string]string) (Document, error) {
	raw, err := doc.JSON()
	if err != nil {
		return Document{}, err
	}
	result, err := Normalize(raw)
	if err != nil {
		return result, err
	}
	var walk func(Object)
	walk = func(node Object) {
		attrs, _ := node["attrs"].(map[string]any)
		kind, _ := node["type"].(string)
		set := func(key string, values map[string]string) {
			if id, ok := attrs[key].(string); ok {
				if target, found := values[id]; found {
					attrs[key] = target
				}
			}
		}
		switch kind {
		case "multitableView":
			set("noteId", notes)
			set("tableId", entities)
			set("viewId", entities)
		case "documentDirectory":
			set("parentId", notes)
		case "documentReference", "documentCard":
			if attrs["kind"] == nil || attrs["kind"] == "note" {
				set("noteId", notes)
			}
		}
		children, _ := node["content"].([]any)
		for _, child := range children {
			if value, ok := child.(map[string]any); ok {
				walk(value)
			}
		}
	}
	walk(result.Value)
	raw, err = result.JSON()
	if err != nil {
		return result, err
	}
	return Normalize(raw)
}
