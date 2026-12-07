package mcpserver

import (
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

func TestOptionalKnowledgeBaseSelectorsRejectsMalformedAndBlank(t *testing.T) {
	omitted, err := optionalKnowledgeBaseSelectors(mcp.CallToolRequest{Params: mcp.CallToolParams{
		Arguments: map[string]any{"query": "hello"},
	}})
	require.NoError(t, err)
	require.Nil(t, omitted, "an omitted selector keeps the endpoint default scope")

	valid, err := optionalKnowledgeBaseSelectors(mcp.CallToolRequest{Params: mcp.CallToolParams{
		Arguments: map[string]any{"knowledge_base_ids": []any{"kb-1", "kb-2"}},
	}})
	require.NoError(t, err)
	require.Equal(t, []string{"kb-1", "kb-2"}, valid)

	for _, raw := range []any{42, "kb-1", map[string]any{"id": "kb-1"}, []any{"kb-1", 7}} {
		_, err := optionalKnowledgeBaseSelectors(mcp.CallToolRequest{Params: mcp.CallToolParams{
			Arguments: map[string]any{"knowledge_base_ids": raw},
		}})
		require.Error(t, err, "malformed selector %#v must not widen to the allowlist", raw)
	}

	_, err = optionalKnowledgeBaseSelectors(mcp.CallToolRequest{Params: mcp.CallToolParams{
		Arguments: map[string]any{"knowledge_base_ids": []any{"kb-1", "  "}},
	}})
	require.Error(t, err, "a blank selector must not be dropped")
}
