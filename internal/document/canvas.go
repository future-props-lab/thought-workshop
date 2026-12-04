package document

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
)

var canvasColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func validateCanvas(value any) error {
	fail := func() error { return bad("画板数据无效或版本不支持") }
	scene := object(value)
	if !exactKeys(scene, "sceneVersion", "title", "elements", "edges") || !integerBetween(scene["sceneVersion"], 1, 2) || !stringBound(scene["title"], 5000) {
		return fail()
	}
	items, itemOK := scene["elements"].([]any)
	edges, edgeOK := scene["edges"].([]any)
	if !itemOK || !edgeOK || len(items) > 1000 || len(edges) > 2000 {
		return fail()
	}
	version, _ := integer(scene["sceneVersion"])
	v2 := version.Int64() == 2
	elements := map[string]Object{}
	required := []string{"id", "kind", "x", "y", "width", "height", "text", "fill", "stroke"}
	allowed := append(slices.Clone(required), "icon", "assetId", "parentId")
	if v2 {
		allowed = append(allowed, "fontSize", "textAlign")
	}
	for _, value := range items {
		item := object(value)
		for _, key := range required {
			if _, found := item[key]; !found {
				return fail()
			}
		}
		if !keysWithin(item, allowed...) || !matches(identifier100, item["id"]) || elements[text(item["id"])] != nil || !slices.Contains(rules.CanvasKinds, text(item["kind"])) || !stringBound(item["text"], 5000) {
			return fail()
		}
		if value, found := item["fontSize"]; found && !integerBetween(value, 10, 72) {
			return fail()
		}
		if value, found := item["textAlign"]; found && !slices.Contains([]any{"left", "center", "right"}, value) {
			return fail()
		}
		for _, key := range []string{"x", "y", "width", "height"} {
			n, ok := item[key].(json.Number)
			if !ok {
				return fail()
			}
			value, err := n.Float64()
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > 100000 || ((key == "width" || key == "height") && value < 20) {
				return fail()
			}
		}
		if !matches(canvasColor, item["fill"]) || !matches(canvasColor, item["stroke"]) {
			return fail()
		}
		if value, found := item["icon"]; found && !slices.Contains(rules.CanvasIcons, text(value)) {
			return fail()
		}
		if item["kind"] == "image" {
			if !stringBound(item["assetId"], 500) || text(item["assetId"]) == "" {
				return fail()
			}
		} else if _, found := item["assetId"]; found {
			return fail()
		}
		if value, found := item["parentId"]; found && !matches(identifier100, value) {
			return fail()
		}
		elements[text(item["id"])] = item
	}
	for _, item := range elements {
		if id, found := item["parentId"]; found {
			parent := elements[text(id)]
			_, nested := parent["parentId"]
			if parent == nil || parent["id"] == item["id"] || parent["kind"] != "frame" || nested || item["kind"] == "frame" {
				return fail()
			}
		}
	}
	seen := map[string]bool{}
	for _, value := range edges {
		edge := object(value)
		required := []string{"id", "source", "target", "label", "arrow", "style"}
		for _, key := range required {
			if _, found := edge[key]; !found {
				return fail()
			}
		}
		allowed := slices.Clone(required)
		if v2 {
			allowed = append(allowed, "sourceAnchor", "targetAnchor")
		}
		if !keysWithin(edge, allowed...) || !matches(identifier100, edge["id"]) || seen[text(edge["id"])] || elements[text(edge["id"])] != nil || !matches(identifier100, edge["source"]) || !matches(identifier100, edge["target"]) || elements[text(edge["source"])] == nil || elements[text(edge["target"])] == nil || edge["source"] == edge["target"] || !stringBound(edge["label"], 5000) || !boolean(edge["arrow"]) || !slices.Contains([]any{"straight", "step"}, edge["style"]) {
			return fail()
		}
		for _, key := range []string{"sourceAnchor", "targetAnchor"} {
			if value, found := edge[key]; found && !slices.Contains([]any{"left", "right", "top", "bottom"}, value) {
				return fail()
			}
		}
		seen[text(edge["id"])] = true
	}
	return nil
}
