package router

import (
	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/handler"
)

// No API key group: even run_evaluations / full_access on the legacy API
// does not grant access to end-user submissions.
func RegisterQualityRoutes(v1 *gin.RouterGroup, h *handler.QualityHandler, g *rbacGuards) {
	q := v1.Group("/quality")
	q.GET("/features", g.Viewer(), h.QualityFeatures)
	q.POST("/probes", g.Admin(), h.Probe)
}
