package handler

import (
	"context"
	"net/http"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type platformUserConsole interface {
	BulkPlatformUsers(context.Context, string, types.PlatformUserBulkRequest) ([]types.PlatformUserBulkResult, error)
	PlatformUserDetails(context.Context, string) (*types.PlatformUserDetails, error)
}

// BulkPlatformUsers previews or applies employee imports and account status changes.
func (h *SystemHandler) BulkPlatformUsers(c *gin.Context) {
	store, ok := h.userSvc.(platformUserConsole)
	if !ok {
		c.JSON(503, gin.H{"error": "Platform user management unavailable"})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024*1024)
	var request types.PlatformUserBulkRequest
	if c.ShouldBindJSON(&request) != nil {
		c.JSON(400, gin.H{"error": "Invalid bulk request"})
		return
	}
	actor, _ := types.UserIDFromContext(c.Request.Context())
	results, err := store.BulkPlatformUsers(c.Request.Context(), actor, request)
	if err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if request.Apply {
		for _, result := range results {
			if result.Error == "" && result.UserID != "" && result.Action != "skipped_duplicate" {
				h.emitAdminAudit(
					c.Request.Context(),
					types.AuditAction("system.user_bulk_"+request.Operation),
					&types.User{ID: result.UserID},
					map[string]any{
						"row":       result.Row,
						"result":    result.Action,
						"tenant_id": request.TenantID,
						"role":      request.Role,
					},
				)
			}
		}
	}
	c.JSON(200, gin.H{"results": results, "applied": request.Apply})
}

// PlatformUserDetails returns memberships and MCP metadata without key secrets.
func (h *SystemHandler) PlatformUserDetails(c *gin.Context) {
	store, ok := h.userSvc.(platformUserConsole)
	if !ok {
		c.JSON(503, gin.H{"error": "Platform user management unavailable"})
		return
	}
	details, err := store.PlatformUserDetails(c.Request.Context(), c.Param("user_id"))
	if err != nil {
		c.JSON(503, gin.H{"error": "User details unavailable"})
		return
	}
	c.JSON(200, details)
}
