package mcpserver

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPersonalWikiCursorSchemaKeepsExactReadAndAdvertisesSearchScope(t *testing.T) {
	s := NewPersonalServer(false, nil)
	r := httptest.NewRequest(
		"POST",
		"/api/v1/mcp/personal",
		bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`),
	)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, r)
	require.Equal(t, 200, w.Code)
	var response struct {
		Result struct {
			Tools []struct {
				Name        string
				InputSchema struct{ Properties map[string]json.RawMessage }
			}
		}
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	seen := map[string]bool{}
	for _, tool := range response.Result.Tools {
		switch tool.Name {
		case "wiki_index", "wiki_search":
			require.Contains(t, tool.InputSchema.Properties, "cursor")
			seen[tool.Name] = true
		case "wiki_read_page":
			require.NotContains(t, tool.InputSchema.Properties, "cursor")
			seen[tool.Name] = true
		}
		if tool.Name == "wiki_search" {
			require.Contains(t, tool.InputSchema.Properties, "knowledge_base_ids")
			require.Contains(t, string(tool.InputSchema.Properties["cursor"]), "knowledge_base_ids")
		}
	}
	require.Len(t, seen, 3)
}
