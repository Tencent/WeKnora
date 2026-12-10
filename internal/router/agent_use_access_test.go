package router

import (
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAgentUseAccessPolicyRoutesRequireFullAccessKeys(t *testing.T) {
	gin.SetMode(gin.TestMode)
	g := &rbacGuards{}
	RegisterCustomAgentRoutes(gin.New().Group("/api/v1"), &handler.CustomAgentHandler{}, g)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		policy := mustLookupAPIKeyPolicy(t, g, method, "/api/v1/agents/:id/use-access")
		require.True(t, policy.RequireFullAccess)
		require.Empty(t, policy.Capabilities)
	}
}
