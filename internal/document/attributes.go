package document

import "slices"

func validateAttrs(kind string, value any) error {
	values, ok := value.(map[string]any)
	if !ok {
		return bad("不支持的富文本属性")
	}
	for key, value := range values {
		if !slices.Contains(rules.Attrs[kind], key) {
			return bad("不支持的富文本属性")
		}
		if value == nil {
			continue
		}
		switch key {
		case "color", "backgroundColor":
			if !matches(color, value) {
				return bad("颜色格式无效")
			}
		case "fontSize":
			if !matches(fontSize, value) {
				return bad("字号无效")
			}
		case "fontFamily":
			if !slices.Contains([]any{"sans-serif", "serif", "monospace"}, value) {
				return bad("字体无效")
			}
		case "textAlign":
			if !slices.Contains([]any{"left", "center", "right", "justify"}, value) {
				return bad("对齐方式无效")
			}
		case "align":
			if kind == "image" && !slices.Contains([]any{"left", "center", "right"}, value) {
				return bad("图片对齐方式无效")
			}
		case "level", "colspan", "rowspan", "width", "height", "start":
			if !integerBetween(value, 1, 10000) || (key == "level" && !integerBetween(value, 1, 6)) {
				return bad("尺寸或编号无效")
			}
		case "cropLeft", "cropTop", "cropWidth", "cropHeight":
			if !integerBetween(value, 0, 100) || ((key == "cropWidth" || key == "cropHeight") && !integerBetween(value, 1, 100)) {
				return bad("图片裁剪参数无效")
			}
		case "colwidth":
			widths, ok := value.([]any)
			if !ok || len(widths) > 100 {
				return bad("列宽无效")
			}
			for _, width := range widths {
				if !boolean(width) && !integerBetween(width, 0, 10000) {
					return bad("列宽无效")
				}
			}
		case "checked", "open":
			if !boolean(value) {
				return bad("开关属性无效")
			}
		case "href":
			if v, ok := value.(string); !ok || !safeLink(v) {
				return bad("链接仅支持 http、https 和 mailto")
			}
		case "byteSize":
			if n, ok := integer(value); !ok || n.Sign() < 0 {
				return bad("文件大小无效")
			}
		}
		if slices.Contains([]string{"alt", "title", "caption", "assetId", "filename", "mimeType", "latex", "source", "language", "target", "rel", "class", "align", "type"}, key) && !stringBound(value, 50000) {
			return bad("富文本属性无效")
		}
	}
	if kind == "callout" {
		if !slices.Contains([]any{"info", "note", "success", "warning", "danger", "tip"}, values["variant"]) {
			return bad("提示块类型无效")
		}
		if values["title"] != nil && !stringBound(values["title"], 240) {
			return bad("提示块标题无效")
		}
	}
	if kind == "documentCard" || kind == "documentDirectory" {
		if err := validateNavigation(kind, values); err != nil {
			return err
		}
	}
	if kind == "documentReference" {
		if !slices.Contains([]any{"note", "official"}, values["kind"]) || !stringBound(values["label"], 240) || text(values["label"]) == "" {
			return bad("文档引用无效")
		}
		if values["customLabel"] != nil && !stringBound(values["customLabel"], 240) {
			return bad("引用显示文字无效")
		}
		if values["kind"] == "note" {
			if !matches(identifier36, values["noteId"]) || truth(values["libraryId"]) || truth(values["documentId"]) {
				return bad("文档引用标识无效")
			}
		} else if truth(values["noteId"]) || !matches(officialID, values["libraryId"]) || !matches(officialID, values["documentId"]) {
			return bad("官方引用标识无效")
		}
	}
	if kind == "multitableView" && (truth(values["noteId"]) || truth(values["tableId"]) || truth(values["viewId"])) {
		for _, key := range []string{"noteId", "tableId", "viewId"} {
			if !matches(identifier36, values[key]) {
				return bad("多维表格引用无效")
			}
		}
	}
	if kind == "canvas" {
		if err := validateCanvas(values["scene"]); err != nil {
			return err
		}
	}
	if (kind == "image" || kind == "attachment") && !truth(values["assetId"]) {
		return bad("图片必须引用已上传的文件")
	}
	if kind == "image" {
		present := 0
		keys := []string{"cropLeft", "cropTop", "cropWidth", "cropHeight"}
		for _, key := range keys {
			if values[key] != nil {
				present++
			}
		}
		if present != 0 && present != 4 {
			return bad("图片裁剪参数必须完整")
		}
		if present == 4 {
			left, _ := integer(values["cropLeft"])
			top, _ := integer(values["cropTop"])
			width, _ := integer(values["cropWidth"])
			height, _ := integer(values["cropHeight"])
			if left.Int64()+width.Int64() > 100 || top.Int64()+height.Int64() > 100 {
				return bad("图片裁剪区域无效")
			}
		}
	}
	return nil
}

func validateNavigation(kind string, values Object) error {
	if kind == "documentDirectory" {
		if !slices.Contains([]any{"list", "cards"}, fallback(values, "style", "list")) {
			return bad("目录展示方式无效")
		}
		if values["parentId"] != nil && !matches(identifier100, values["parentId"]) {
			return bad("父文档标识无效")
		}
		return nil
	}
	if !slices.Contains([]any{"standard", "featured"}, fallback(values, "style", "standard")) {
		return bad("文档卡片样式无效")
	}
	if !stringBound(fallback(values, "eyebrow", ""), 240) {
		return bad("引导文字无效")
	}
	cardKind := fallback(values, "kind", "note")
	if !slices.Contains([]any{"note", "official"}, cardKind) {
		return bad("文档卡片类型无效")
	}
	if cardKind == "note" {
		if truth(values["libraryId"]) || truth(values["documentId"]) || (values["noteId"] != nil && !matches(identifier36, values["noteId"])) {
			return bad("文档卡片标识无效")
		}
	} else if truth(values["noteId"]) || !matches(officialID, values["libraryId"]) || !matches(officialID, values["documentId"]) {
		return bad("官方卡片标识无效")
	}
	return nil
}
