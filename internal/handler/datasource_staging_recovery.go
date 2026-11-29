package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var stagingResourceIDPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (h *DataSourceHandler) stagingRecoveryService(c *gin.Context) (interfaces.DataSourceStagingRecoveryService, bool) {
	if !stagingResourceIDPattern.MatchString(c.Param("resource_id")) {
		_ = c.Error(apperrors.NewBadRequestError("Invalid staging resource ID"))
		return nil, false
	}
	_, status, message := h.getOwnedDataSource(c.Request.Context(), h.getTenantID(c), c.Param("id"))
	if status != http.StatusOK {
		c.JSON(status, gin.H{"error": message})
		return nil, false
	}
	service, ok := h.service.(interfaces.DataSourceStagingRecoveryService)
	if !ok {
		_ = c.Error(apperrors.NewServiceUnavailableError("Controlled staging recovery is unavailable"))
		return nil, false
	}
	return service, true
}

// StagingRecoveryPlan returns an authorized, content-free preview for one resource.
func (h *DataSourceHandler) StagingRecoveryPlan(c *gin.Context) {
	service, ok := h.stagingRecoveryService(c)
	if !ok {
		return
	}
	plan, err := service.StagingRecoveryPlan(c.Request.Context(), c.Param("id"), c.Param("resource_id"))
	if err != nil {
		writeDocumentReparseError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": plan})
}

// RetryStagingResource accepts an explicit request bound to the current preview.
func (h *DataSourceHandler) RetryStagingResource(c *gin.Context) {
	service, ok := h.stagingRecoveryService(c)
	if !ok {
		return
	}
	var request struct {
		BindingSHA256 string                           `json:"binding_sha256"`
		ProcessConfig *types.KnowledgeProcessOverrides `json:"process_config,omitempty"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 256<<10)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || !stagingResourceIDPattern.MatchString(request.BindingSHA256) {
		_ = c.Error(apperrors.NewBadRequestError("Invalid staging recovery request"))
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		_ = c.Error(apperrors.NewBadRequestError("Invalid staging recovery request"))
		return
	}
	status, err := service.RequestStagingRecovery(
		c.Request.Context(),
		c.Param("id"),
		c.Param("resource_id"),
		request.BindingSHA256,
		request.ProcessConfig,
	)
	if err != nil {
		writeDocumentReparseError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "data": status})
}

// StagingRecoveryStatus returns the last accepted recovery intent's state.
func (h *DataSourceHandler) StagingRecoveryStatus(c *gin.Context) {
	service, ok := h.stagingRecoveryService(c)
	if !ok {
		return
	}
	status, err := service.StagingRecoveryStatus(c.Request.Context(), c.Param("id"), c.Param("resource_id"))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": nil})
		return
	}
	if err != nil {
		writeDocumentReparseError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": status})
}
