package document

import "slices"

// RemapImport detaches a portable document, translates package-owned IDs and
// retains labels for references outside the package. It cannot import grants
// or turn an unavailable link into access to a destination's private content.
func (doc Document) RemapImport(notes, entities, assets map[string]string) (Document, []string, error) {
	raw, err := doc.JSON()
	if err != nil {
		return Document{}, nil, err
	}
	result, err := Normalize(raw)
	if err != nil {
		return result, nil, err
	}
	warnings := map[string]bool{}
	var walk func(Object) error
	walk = func(node Object) error {
		kind := text(node["type"])
		attrs := object(node["attrs"])
		if kind == "multitableView" && text(attrs["noteId"]) != "" {
			if id, found := notes[text(attrs["noteId"])]; found {
				attrs["noteId"] = id
				for _, key := range []string{"tableId", "viewId"} {
					if id, found := entities[text(attrs[key])]; found {
						attrs[key] = id
					}
				}
			} else {
				clear(node)
				node["type"] = "paragraph"
				node["content"] = []any{Object{"type": "text", "text": "多维表格引用不可用（源表不在备份内）"}}
				warnings["包外多维表格引用已保留为文字"] = true
			}
		}
		if kind == "documentDirectory" && text(attrs["parentId"]) != "" {
			if target, found := notes[text(attrs["parentId"])]; found {
				attrs["parentId"] = target
			} else {
				attrs["parentId"] = nil
			}
		}
		if (kind == "documentReference" || kind == "documentCard") && (attrs["kind"] == nil || attrs["kind"] == "note") && text(attrs["noteId"]) != "" {
			if target, found := notes[text(attrs["noteId"])]; found {
				attrs["noteId"] = target
			} else {
				label := text(attrs["customLabel"])
				if label == "" {
					label = text(attrs["label"])
				}
				if label == "" {
					label = "文档不可访问"
				}
				if kind == "documentCard" {
					attrs["noteId"] = nil
				} else {
					clear(node)
					node["type"] = "text"
					node["text"] = label
				}
				warnings["包外文档引用已保留为文字："+label] = true
			}
		}
		if kind == "image" || kind == "attachment" {
			target, found := assets[text(attrs["assetId"])]
			if !found {
				return bad("备份缺少引用文件")
			}
			attrs["assetId"] = target
		}
		if kind == "canvas" {
			for _, value := range list(object(attrs["scene"])["elements"]) {
				element := object(value)
				if element["kind"] == "image" {
					target, found := assets[text(element["assetId"])]
					if !found {
						return bad("备份缺少画板图片")
					}
					element["assetId"] = target
				}
			}
		}
		for _, child := range list(node["content"]) {
			if err := walk(object(child)); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(result.Value); err != nil {
		return result, nil, err
	}
	raw, err = result.JSON()
	if err != nil {
		return result, nil, err
	}
	result, err = Normalize(raw)
	ordered := make([]string, 0, len(warnings))
	for value := range warnings {
		ordered = append(ordered, value)
	}
	slices.Sort(ordered)
	return result, ordered, err
}
