package router

import (
	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/handler"
)

// RegisterQualityRoutes registers Web-only feedback and tenant administration endpoints.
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
	q.GET("/tests", g.Admin(), h.Tests)
	q.POST("/tests", g.Admin(), h.SaveTest)
	q.GET("/tests/:id", g.Admin(), h.Test)
	q.POST("/tests/:id/versions", g.Admin(), h.TestVersion)
	q.GET("/suites", g.Admin(), h.Suites)
	q.POST("/suites", g.Admin(), h.SaveSuite)
	q.GET("/suites/:id", g.Admin(), h.Suite)
	q.POST("/suites/:id/versions", g.Admin(), h.SuiteVersion)
	q.GET("/runs", g.Admin(), h.Runs)
	q.POST("/runs", g.Admin(), h.StartRun)
	q.GET("/runs/:id", g.Admin(), h.Run)
	q.GET("/runs/:id/items", g.Admin(), h.Items)
	q.POST("/runs/:id/cancel", g.Admin(), h.Cancel)
	q.POST("/runs/:id/retry", g.Admin(), h.Retry)
	q.POST("/runs/:id/items/:item_id/reviews", g.Admin(), h.Review)
	q.GET("/cases/:id/repairs", g.Admin(), h.Repairs)
	q.POST("/cases/:id/repairs", g.Admin(), h.Propose)
	q.POST("/repairs/:id/transitions", g.Admin(), h.TransitionRepair)
	q.POST("/cases/:id/drafts", g.Admin(), h.Draft)
	q.POST("/repairs/:id/apply", g.Admin(), h.Apply)
}
