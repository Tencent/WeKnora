package mcpserver

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPersonalWikiCursorPassesHTTPBoundaryOnlyForSupportedTools(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cursor any
		want   int
	}{
		{"wiki_index", "opaque-continuation", 200},
		{"wiki_search", "opaque-continuation", 200},
		{"wiki_index", strings.Repeat("a", 2048), 200},
		{"wiki_search", strings.Repeat("a", 2049), 400},
		{"wiki_index", 123, 400},
		{"wiki_index", nil, 400},
		{"wiki_read_page", "opaque-continuation", 400},
		{"read_document", "opaque-continuation", 400},
	} {
		t.Run(tc.name+"/"+http.StatusText(tc.want), func(t *testing.T) {
			body, err := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"method":  "tools/call",
				"params": map[string]any{
					"name":      tc.name,
					"arguments": map[string]any{"cursor": tc.cursor},
				},
			})
			require.NoError(t, err)
			called := false
			h := personalHTTPBoundary(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				called = true
				w.WriteHeader(http.StatusOK)
			}), personalPath)
			r := httptest.NewRequest(http.MethodPost, personalPath, bytes.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			require.Equal(t, tc.want, w.Code)
			require.Equal(t, tc.want == 200, called)
		})
	}
}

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
