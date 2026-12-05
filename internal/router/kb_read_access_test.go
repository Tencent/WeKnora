package router

import (
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestKBReadAccessPolicyRoutesRequireFullAccessKeys(t *testing.T) {
	gin.SetMode(gin.TestMode)
	g := &rbacGuards{}
	RegisterKnowledgeBaseRoutes(gin.New().Group("/api/v1"), &handler.KnowledgeBaseHandler{}, g)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		policy := mustLookupAPIKeyPolicy(t, g, method, "/api/v1/knowledge-bases/:id/read-access")
		require.True(t, policy.RequireFullAccess)
		require.Empty(t, policy.Capabilities)
	}
}
