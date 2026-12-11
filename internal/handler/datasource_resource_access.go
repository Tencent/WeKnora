package handler

import (
	"context"
	"net/http"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// ProbeResourceAccess checks selected resources without changing the data source.
func (h *DataSourceHandler) ProbeResourceAccess(c *gin.Context) {
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	id := c.Param("id")
	if _, status, msg := h.getOwnedDataSource(c.Request.Context(), tenantID, id); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}
	var req struct {
		ResourceIDs []string `json:"resource_ids"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if c.ShouldBindJSON(&req) != nil || len(req.ResourceIDs) < 1 || len(req.ResourceIDs) > 20 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid resource selection (1-20 resources)"})
		return
	}
	probe, ok := h.service.(interface {
		ProbeDataSourceResourceAccess(context.Context, string, []string) (*types.DataSourceResourceAccessReport, error)
	})
	if !ok {
		c.JSON(http.StatusNotImplemented, gin.H{"error": "Resource access probe unavailable"})
		return
	}
	report, err := probe.ProbeDataSourceResourceAccess(c.Request.Context(), id, req.ResourceIDs)
	if err != nil {
		// Provider/configuration errors can contain internal URLs or sensitive
		// parameters. Detailed item results already carry safe classified text.
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Resource access could not be verified; check application configuration and authorization",
		})
		return
	}
	c.JSON(http.StatusOK, report)
}
