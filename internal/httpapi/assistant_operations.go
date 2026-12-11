package httpapi

import (
	"github.com/future-props-lab/fpl-core/packages/go/apphost"
	"net/http"
)

// InstallAssistantOperations publishes declared capabilities implemented by this provider.
// Public IDs preserve the original automation contract; data stays in this app.
func InstallAssistantOperations(mux *http.ServeMux, peers ...*apphost.PeerRoutes) error {
	return apphost.InstallAssistantCapabilities(mux, []apphost.ReadOperation{
		{ID: "thought.knowledge_bases", Resource: "thought", Path: "/v1/thought-workshop/knowledge-bases", Summary: "列出本账号知识库", Query: []string{"query", "trash"}},
		{ID: "thought.knowledge_base", Project: true, Resource: "thought", Path: "/v1/thought-workshop/knowledge-bases/{project_id}", Summary: "读取本账号知识库"},
		{ID: "thought.directory", Resource: "thought", Path: "/v1/thought-workshop/knowledge-bases/{project_id}/directory", Summary: "读取本账号知识库目录"},
		{ID: "thought.list_notes", Resource: "thought", Path: "/v1/thought-workshop/notes", Summary: "列出本账号笔记", Query: []string{"knowledge_base_id", "query", "parent_id", "tag", "view", "sort", "offset", "limit"}, RequiredQuery: []string{"knowledge_base_id"}},
		{ID: "thought.get_note", Resource: "thought", Path: "/v1/thought-workshop/notes/{note_id}", Summary: "读取本账号笔记"},
	}, thoughtAssistantWrites(), peers...)
}

func thoughtAssistantWrites() []apphost.WriteOperation {
	properties := func() map[string]any {
		return map[string]any{"title": map[string]any{"type": "string"}, "description": map[string]any{"type": "string"}, "cover_asset_id": map[string]any{"type": []string{"string", "null"}}}
	}
	create := map[string]any{"type": "object", "properties": properties(), "required": []string{"title"}, "additionalProperties": false}
	updateProperties := properties()
	updateProperties["expected_revision"] = map[string]any{"type": "integer", "minimum": 0}
	update := map[string]any{"type": "object", "properties": updateProperties, "required": []string{"title", "expected_revision"}, "additionalProperties": false}
	return []apphost.WriteOperation{
		{ID: "thought.create_knowledge_base", Resource: "thought", Method: "POST", Path: "/v1/thought-workshop/knowledge-bases", Summary: "创建本账号知识库（需批准）", BodySchema: create},
		{ID: "thought.update_knowledge_base", Resource: "thought", Method: "PUT", Path: "/v1/thought-workshop/knowledge-bases/{project_id}", Summary: "按修订保存本账号知识库（需批准）", BodySchema: update},
	}
}
