package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

func registerDocumentShareLinkRoutes(v1 *gin.RouterGroup, h *handler.DocumentShareLinkHandler) {
	noStore := func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		c.Header("Referrer-Policy", "no-referrer")
		c.Next()
	}
	links := v1.Group("/document-share-links", noStore)
	links.GET("/capabilities", h.Capabilities)
	links.POST("", h.Issue)
	links.GET("", h.List)
	links.DELETE("/:id", h.Revoke)
	links.POST("/redeem", h.Redeem(false))
	links.GET("/content", h.Content)
	links.GET("/chunks", h.Chunks(false))
	links.GET("/preview", h.Preview(false))
	links.HEAD("/preview", h.Preview(false))

	public := v1.Group("/public/document-share-links", noStore)
	public.POST("/redeem", h.Redeem(true))
	public.GET("/chunks", h.Chunks(true))
	public.GET("/preview", h.Preview(true))
	public.HEAD("/preview", h.Preview(true))
}
