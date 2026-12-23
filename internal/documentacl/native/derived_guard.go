package native

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
)

// UnrestrictedKnowledgeBase isolates derived Wiki and Graph data while any
// document in the KB is restricted. Native KB operation checks run first.
func (g *DocumentGuard) UnrestrictedKnowledgeBase(param string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if g == nil || g.check == nil || c.Param(param) == "" {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
			return
		}
		checker, ok := g.check.(interface {
			CheckKnowledgeBaseTransfer(context.Context, string) (bool, error)
		})
		if !ok {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
			return
		}
		allowed, err := checker.CheckKnowledgeBaseTransfer(c.Request.Context(), c.Param(param))
		if err != nil {
			respondError(c, err)
			c.Abort()
			return
		}
		if !allowed {
			c.AbortWithStatusJSON(
				http.StatusForbidden,
				gin.H{"error": "derived content unavailable for restricted knowledge base"},
			)
			return
		}
		c.Next()
	}
}
