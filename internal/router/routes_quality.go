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
	q.GET("/sampling", g.Admin(), h.Sampling)
	q.PUT("/sampling", g.Admin(), h.SetSampling)
	q.GET("/sessions/:id/messages/:message_id/feedback", g.Viewer(), h.Feedback)
	q.PUT("/sessions/:id/messages/:message_id/feedback", g.Viewer(), h.SetFeedback)
	q.DELETE("/sessions/:id/messages/:message_id/feedback", g.Viewer(), h.Withdraw)
	q.GET("/sessions/:id/messages/:message_id/share-preview", g.Viewer(), h.Preview)
	q.POST("/sessions/:id/feedback-query", g.Viewer(), h.FeedbackQuery)
	q.GET("/cases", g.Admin(), h.Cases)
	q.GET("/cases/:id", g.Admin(), h.Case)
	q.GET("/cases/:id/evidence", g.Admin(), h.Evidence)
	q.PATCH("/cases/:id", g.Admin(), h.Triage)
	q.POST("/cases/:id/transitions", g.Admin(), h.Transition)
}
