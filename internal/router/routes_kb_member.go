package router

import (
	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/handler"
)

// RegisterKBMemberRoutes wires the KB ACL member/visibility API (design §9.1).
//
// JWT guard floor:
//   - GET members: Viewer + KB read — "can read the KB" is the only gate; the
//     service withholds tenant_role from callers that cannot manage members.
//   - POST/PUT/DELETE members, PUT visibility: Contributor + KB read. The
//     service then enforces the real member-management matrix (R1–R8): tenant
//     Owner/Admin, the creator with Contributor+, or a members-state KB admin
//     member with Contributor+.
//
// API keys are deliberately NOT granted: these routes are registered on the
// raw group instead of an apiKeyGroup, so middleware.APIKeyRouteAuthorizer
// default-denies every X-API-Key principal (design §9.1 "default-deny" and
// §9.7-7). Do not move them into an apiKeyGroup without a design change.
func RegisterKBMemberRoutes(r *gin.RouterGroup, h *handler.KBMemberHandler, g *rbacGuards) {
	if h == nil {
		return
	}
	kb := r.Group("/knowledge-bases/:id")
	{
		kb.GET("/members", g.Viewer(), g.KBAccessRead("id"), h.ListMembers)
		kb.POST("/members", g.Contributor(), g.KBAccessRead("id"), h.AddMember)
		kb.PUT("/members/:user_id", g.Contributor(), g.KBAccessRead("id"), h.UpdateMemberRole)
		kb.DELETE("/members/:user_id", g.Contributor(), g.KBAccessRead("id"), h.RemoveMember)
		// Visibility is a KB-level setting, but the user-facing action is
		// member management ("who may see this KB"), so it follows the member
		// routes' floor instead of OwnedKBOrAdmin: the creator stays in charge
		// without needing workspace Admin.
		kb.PUT("/visibility", g.Contributor(), g.KBAccessRead("id"), h.UpdateVisibility)
	}
}
