package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterRequirementImpactRoutes wires the persisted regression-scope
// reports and the explicit impact-analysis entry point. Read routes are
// Viewer+ with KB read access; analysis mutates persisted snapshots and
// therefore requires KB owner/admin plus write access, matching the
// knowledge upload routes.
func RegisterRequirementImpactRoutes(r *gin.RouterGroup, h *handler.RequirementImpactHandler, g *rbacGuards) {
	if h == nil {
		return
	}
	kb := g.apiKeyGroup(r.Group("/knowledge-bases/:id"), apiKeyIngest(apiKeyFullAccess()))
	kbRead := kb.With(apiKeyRetrieve(apiKeyFullAccess()))
	kbRead.GET("/impact-reports", g.Viewer(), g.KBAccessRead("id"), h.ListReports)
	kbRead.GET("/impact-reports/:report_id", g.Viewer(), g.KBAccessRead("id"), h.GetReport)
	kb.POST("/knowledge/:knowledge_id/iteration-cases",
		g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), h.GenerateIterationCases)
	kb.POST("/knowledge/:knowledge_id/impact-analysis",
		g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), h.AnalyzeKnowledge)
}
