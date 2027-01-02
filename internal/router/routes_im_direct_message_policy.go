package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterIMDirectMessagePolicyRoutes mounts the per-tenant direct-message
// policy API. It is a sibling of the IM channel routes so the upstream group
// definition stays untouched: this feature is a customization and should not
// add merge surface to a file that changes often.
func RegisterIMDirectMessagePolicyRoutes(
	r *gin.RouterGroup,
	h *handler.IMDirectMessagePolicyHandler,
	g *rbacGuards,
) {
	if h == nil {
		return
	}
	policies := g.apiKeyGroup(
		r.Group("/im-direct-message-policies"), apiKeyManageChannels(apiKeyFullAccess()),
	)
	// The tenant is read from the authenticated context inside the handler, so
	// these routes never accept a tenant_id from the caller.
	policies.GET("", g.Admin(), h.List)
	policies.PUT("", g.Admin(), h.Upsert)
	policies.DELETE("", g.Admin(), h.Delete)
}
