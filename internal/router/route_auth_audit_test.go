package router

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAssertPreAuthRoutesAreReviewed(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("accepts reviewed pre-auth surfaces", func(t *testing.T) {
		r := gin.New()
		r.GET("/health", func(*gin.Context) {})
		r.GET("/swagger/*any", func(*gin.Context) {})
		r.GET("/r/:token", func(*gin.Context) {})
		r.HEAD("/r/:token", func(*gin.Context) {})
		r.GET("/api/v1/embed-frame-policy", func(*gin.Context) {})
		r.POST("/api/v1/im/callback/:channel_id", func(*gin.Context) {})
		r.POST("/api/v1/embed/:channel_id/exchange", func(*gin.Context) {})
		r.POST("/mcp/:endpoint_id", func(*gin.Context) {})
		r.GET("/api/v1/sessions/:id/sandbox/terminal", func(*gin.Context) {})
		r.GET("/api/v1/sessions/:id/sandbox/desktop", func(*gin.Context) {})
		r.GET("/api/v1/local-browser/extension", func(*gin.Context) {})
		require.NotPanics(t, func() {
			assertPreAuthRoutesAreReviewed(r.Routes())
		})
	})

	t.Run("panics on unreviewed route registered before Auth", func(t *testing.T) {
		r := gin.New()
		r.GET("/health", func(*gin.Context) {})
		r.Handle(http.MethodPost, "/api/v1/admin/unprotected", func(*gin.Context) {})
		require.PanicsWithValue(
			t,
			"unreviewed route(s) registered before global Auth middleware: POST /api/v1/admin/unprotected",
			func() {
				assertPreAuthRoutesAreReviewed(r.Routes())
			},
		)
	})
}
