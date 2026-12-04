package handler

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// ListEnterpriseUsers inherits the existing system-admin and API-key guards.
func (h *SystemHandler) ListEnterpriseUsers(c *gin.Context) {
	store, ok := h.userSvc.(interface {
		ListEnterpriseUsers(context.Context, string, int, int) ([]types.EnterpriseUser, int64, error)
	})
	if !ok {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Enterprise profiles unavailable"})
		return
	}
	offset, _ := strconv.Atoi(c.Query("offset"))
	limit, _ := strconv.Atoi(c.Query("limit"))
	search := strings.TrimSpace(c.Query("search"))
	if len(search) > 256 {
		c.JSON(400, gin.H{"error": "Search too long"})
		return
	}
	rows, total, err := store.ListEnterpriseUsers(c.Request.Context(), search, offset, limit)
	if err != nil {
		c.JSON(503, gin.H{"error": "Enterprise profiles unavailable"})
		return
	}
	c.JSON(200, gin.H{"users": rows, "total": total})
}
