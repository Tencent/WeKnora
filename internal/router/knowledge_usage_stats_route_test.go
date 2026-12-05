package router

import (
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// TestKnowledgeUsageStatsRouteIsRegistered guards the document usage
// statistics endpoint. Without the route the feature is unreachable even
// though the citation data already exists on messages.
func TestKnowledgeUsageStatsRouteIsRegistered(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	RegisterKnowledgeBaseRoutes(engine.Group("/api/v1"), &handler.KnowledgeBaseHandler{}, &rbacGuards{})

	const want = "/api/v1/knowledge-bases/:id/usage-stats"
	for _, route := range engine.Routes() {
		if route.Method == http.MethodGet && route.Path == want {
			return
		}
	}
	t.Fatalf("GET %s is not registered", want)
}
