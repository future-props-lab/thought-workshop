package httpapi

import (
	"github.com/future-props-lab/fpl-core/apphost"
	"net/http"
)

// InstallAssistantOperations publishes only reads implemented by this provider.
// Public IDs preserve the original automation contract; data stays in this app.
func InstallAssistantOperations(mux *http.ServeMux, peers ...*apphost.PeerRoutes) error {
	return apphost.InstallAssistantOperations(mux, []apphost.ReadOperation{
		{ID: "thought.knowledge_bases", Resource: "thought", Path: "/v1/thought-workshop/knowledge-bases", Summary: "列出本账号知识库", Query: []string{"query", "trash"}},
		{ID: "thought.knowledge_base", Project: true, Resource: "thought", Path: "/v1/thought-workshop/knowledge-bases/{project_id}", Summary: "读取本账号知识库"},
		{ID: "thought.directory", Resource: "thought", Path: "/v1/thought-workshop/knowledge-bases/{project_id}/directory", Summary: "读取本账号知识库目录"},
		{ID: "thought.list_notes", Resource: "thought", Path: "/v1/thought-workshop/notes", Summary: "列出本账号笔记", Query: []string{"knowledge_base_id", "query", "parent_id", "tag", "view", "sort", "offset", "limit"}, RequiredQuery: []string{"knowledge_base_id"}},
		{ID: "thought.get_note", Resource: "thought", Path: "/v1/thought-workshop/notes/{note_id}", Summary: "读取本账号笔记"},
	}, peers...)
}
