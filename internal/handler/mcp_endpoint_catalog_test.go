package handler

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestMCPEndpointToolChoicesFollowDeployment(t *testing.T) {
	for _, only := range []bool{false, true} {
		h := NewMCPEndpointHandler(nil, &config.Config{KnowledgeOnly: only})
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		h.ListToolCatalog(c)
		var reply struct {
			Data struct {
				Groups   []types.MCPEndpointToolGroup      `json:"groups"`
				Tools    []types.MCPEndpointToolDefinition `json:"tools"`
				Defaults []string                          `json:"default_tools"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
		names := make([]string, 0, len(reply.Data.Tools))
		for _, tool := range reply.Data.Tools {
			names = append(names, tool.Name)
		}
		require.Contains(t, names, types.MCPEndpointToolSearchKnowledge)
		require.Contains(t, reply.Data.Defaults, types.MCPEndpointToolWikiReadPage)
		require.NotContains(t, reply.Data.Defaults, types.MCPEndpointToolDeleteDocument)
		if only {
			require.NotContains(t, names, types.MCPEndpointToolAsk)
			require.NotContains(t, reply.Data.Groups, types.MCPEndpointToolGroupChat)
			require.NotContains(t, reply.Data.Defaults, types.MCPEndpointToolAsk)
		} else {
			require.Contains(t, names, types.MCPEndpointToolAsk)
			require.Contains(t, reply.Data.Groups, types.MCPEndpointToolGroupChat)
			require.Contains(t, reply.Data.Defaults, types.MCPEndpointToolAsk)
		}
	}
}
