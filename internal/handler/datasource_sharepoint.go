package handler

import (
	"net/http"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type sharePointPreviewRequest struct {
	ResourceIDs []string       `json:"resource_ids" binding:"required,min=1,max=1000"`
	Settings    map[string]any `json:"settings"`
}

// PreviewSharePoint uses only stored credentials. Candidate filters and
// selections are transient and do not modify the active synchronization.
// @Summary Preview SharePoint filters without downloading files
// @Tags DataSource
// @Accept json
// @Produce json
// @Param id path string true "Data source ID"
// @Param request body sharePointPreviewRequest true "Selection and extension filters"
// @Success 200 {object} object{success=bool,data=types.ResourcePreview}
// @Failure 400 {object} map[string]string
// @Router /datasource/{id}/preview [post]
func (h *DataSourceHandler) PreviewSharePoint(c *gin.Context) {
	ctx := c.Request.Context()
	tenant := h.getTenantID(c)
	if tenant == 0 {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	ds, status, msg := h.getOwnedDataSource(ctx, tenant, c.Param("id"))
	if status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}
	var candidate sharePointPreviewRequest
	if ds.Type != types.ConnectorTypeSharePoint || c.ShouldBindJSON(&candidate) != nil {
		c.JSON(400, gin.H{"error": "invalid SharePoint preview request"})
		return
	}
	result, err := h.service.PreviewResources(ctx, ds.ID, candidate.ResourceIDs, candidate.Settings)
	if err != nil {
		dataSourceRequestError(c, err, "SharePoint preview failed")
		return
	}
	c.JSON(200, gin.H{"success": true, "data": result})
}
