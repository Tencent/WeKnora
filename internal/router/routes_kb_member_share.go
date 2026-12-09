package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

func registerKBMemberShareRoutes(r *gin.RouterGroup, h *handler.KBMemberShareHandler) {
	noStore := func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Next()
	}
	r.GET("/outgoing-shared-knowledge-bases", noStore, h.ListOutgoing)
	members := r.Group("/knowledge-bases/:id/member-shares", noStore)
	members.GET("", h.List)
	members.POST("", h.Issue)
	members.PATCH("", h.UpdateDefaultPermission)
	members.PATCH("/:member_id", h.UpdatePermission)
	members.DELETE("/:member_id", h.Revoke)
	members.DELETE("", h.Revoke)

	invitations := r.Group("/knowledge-base-invitations", noStore)
	invitations.GET("", h.Enabled)
	invitations.POST("/preview", h.Preview)
	invitations.POST("/accept", h.Accept)
}
