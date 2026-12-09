package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAgentRetrievalReferencesBindOnlyTrustedResults(t *testing.T) {
	row := map[string]any{
		"chunk_id": "chunk-a", "knowledge_id": "document-a", "knowledge_base_id": "library-a",
		"knowledge_title": "Quoted document", "chunk_type": "text", "content": "Verified passage",
	}
	result := &ToolResult{Success: true, Data: map[string]any{"results": []map[string]any{row}}}
	calls := []ToolCall{
		{Name: "call_mcp_tool", Result: result},
		{Name: "search_knowledge", Result: &ToolResult{Data: result.Data}},
	}
	require.Empty(t, AppendAgentKnowledgeReferences(nil, calls))
	calls = append(calls, ToolCall{Name: "search_knowledge", Result: result})
	current := AppendAgentKnowledgeReferences(nil, calls)
	require.Len(t, current, 1)
	require.Equal(t, "Verified passage", current[0].Content)
	require.Equal(t, "library-a", current[0].KnowledgeBaseID)
	require.Equal(t, current, AppendAgentKnowledgeReferences(current, calls))
}

func TestAgentHistoryReferencesFromEarlierToolResults(t *testing.T) {
	doc := &Message{AgentSteps: AgentSteps{{ToolCalls: []ToolCall{
		{Name: "knowledge_search", Result: &ToolResult{Success: true, Data: map[string]any{
			"results": []any{map[string]any{"chunk_id": "a", "knowledge_id": "p", "knowledge_base_id": "kb"}},
		}}},
		{Name: "read_document", Result: &ToolResult{Success: true, Data: map[string]any{
			"display_type": "knowledge_chunks_list", "knowledge_id": "p", "knowledge_base_id": "kb",
			"chunk_ids": []any{"a", "b"},
		}}},
	}}}}
	refs := AgentHistoryReferences(doc)
	require.Len(t, refs, 2)
	require.Equal(t, "b", refs[1].ID)
	require.Equal(t, "p", refs[1].KnowledgeID)
	require.Equal(t, "kb", refs[1].KnowledgeBaseID)
	require.Empty(t, doc.KnowledgeReferences)
}
