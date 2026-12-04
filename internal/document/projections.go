package document

import (
	"slices"
	"strings"
)

func nodeText(node Object) string {
	kind := text(node["type"])
	attributes := object(node["attrs"])
	if kind == "hardBreak" {
		return "\n"
	}
	if kind == "attachment" {
		return text(attributes["filename"])
	}
	value := text(node["text"])
	switch kind {
	case "callout":
		value = text(attributes["title"])
	case "documentCard":
		value = text(attributes["eyebrow"])
	case "documentReference":
		value = text(attributes["customLabel"])
		if value == "" {
			value = text(attributes["label"])
		}
	case "inlineMath", "blockMath":
		value = text(attributes["latex"])
	case "canvas":
		scene := object(attributes["scene"])
		parts := []string{text(scene["title"])}
		for _, item := range list(scene["elements"]) {
			parts = append(parts, text(object(item)["text"]))
		}
		for _, item := range list(scene["edges"]) {
			parts = append(parts, text(object(item)["label"]))
		}
		value = strings.Join(parts, "\n")
	case "mermaid":
		value = text(attributes["source"])
	case "image":
		parts := []string{}
		for _, key := range []string{"caption", "alt"} {
			if label := text(attributes[key]); label != "" {
				parts = append(parts, label)
			}
		}
		value = strings.Join(parts, " ")
	}
	parts := []string{}
	for _, child := range list(node["content"]) {
		parts = append(parts, nodeText(object(child)))
	}
	separator := "\n"
	if slices.Contains([]string{"paragraph", "heading", "detailsSummary", "codeBlock"}, kind) {
		separator = ""
	}
	return value + strings.Join(parts, separator)
}
func (d Document) Text() string { return nodeText(d.Value) }
func (d Document) Files() (images, attachments []string) {
	imageIDs, attachmentIDs := map[string]bool{}, map[string]bool{}
	var visit func(Object)
	visit = func(node Object) {
		kind := text(node["type"])
		attributes := object(node["attrs"])
		if kind == "image" {
			imageIDs[text(attributes["assetId"])] = true
		}
		if kind == "attachment" {
			attachmentIDs[text(attributes["assetId"])] = true
		}
		if kind == "canvas" {
			for _, value := range list(object(attributes["scene"])["elements"]) {
				element := object(value)
				if element["kind"] == "image" {
					imageIDs[text(element["assetId"])] = true
				}
			}
		}
		for _, child := range list(node["content"]) {
			visit(object(child))
		}
	}
	visit(d.Value)
	images, attachments = []string{}, []string{}
	for id := range imageIDs {
		images = append(images, id)
	}
	for id := range attachmentIDs {
		attachments = append(attachments, id)
	}
	slices.Sort(images)
	slices.Sort(attachments)
	return images, attachments
}
