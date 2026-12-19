package router

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/operations"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestKnowledgeOnlyRoutesAndCapabilities(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("LOCAL_STORAGE_BASE_DIR", t.TempDir())
	for _, tc := range []struct {
		name          string
		knowledgeOnly bool
	}{{"full", false}, {"knowledge only", true}} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{KnowledgeOnly: tc.knowledgeOnly, Tenant: &config.TenantConfig{}}
			params := RouterParams{
				Config: cfg, SystemHandler: &handler.SystemHandler{},
				CustomAgentHandler:   &handler.CustomAgentHandler{},
				SandboxConfigHandler: &handler.SandboxConfigHandler{},
				SkillHandler:         &handler.SkillHandler{}, AutomationHandler: &handler.AutomationHandler{},
				MCPEndpointHandler: handler.NewMCPEndpointHandler(nil, cfg),
			}
			if tc.knowledgeOnly {
				// A live dispatcher normally asserts the complete interactive operation catalog at startup.
				params.OperationDispatcher = operations.NewHandlerDispatcher()
			}
			r := NewRouter(params)
			paths := map[string]bool{}
			for _, route := range r.Routes() {
				paths[route.Method+" "+route.Path] = true
			}
			for _, route := range []string{
				"POST /api/v1/knowledge-search", "POST /api/v1/knowledge-bases/:id/hybrid-search",
				"POST /api/v1/knowledge-bases/:id/knowledge/file", "GET /api/v1/knowledgebase/:kb_id/wiki/pages",
				"GET /api/v1/shared-knowledge-bases", "GET /api/v1/mcp-endpoints/tools",
				"GET /api/v1/system/capabilities",
			} {
				require.True(t, paths[route], route)
			}
			for _, route := range []string{
				"POST /api/v1/knowledge-chat/:session_id", "POST /api/v1/agent-chat/:session_id",
				"GET /api/v1/sessions", "GET /api/v1/agents", "GET /api/v1/skills", "GET /api/v1/automations",
				"GET /api/v1/shared-agents", "GET /api/v1/organizations/:id/agent-shares",
				"GET /api/v1/sessions/:id/sandbox/terminal", "POST /api/v1/local-browser/extension/authorize",
				"GET /api/v1/sandbox-configs", "POST /api/v1/sandbox-configs/:id/skills", "GET /api/v1/me/browser",
			} {
				require.Equal(t, !tc.knowledgeOnly, paths[route], route)
			}
			caps := deploymentCapabilitiesFromRouter(params).Capabilities
			for _, key := range []string{"chat", "agents", "settings.sandbox"} {
				require.Equal(t, !tc.knowledgeOnly, caps[key].Supported, key)
				if tc.knowledgeOnly {
					require.Equal(t, "knowledge_only", caps[key].Reason, key)
				}
			}
		})
	}
}
