package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/datasource/connector/confluence"
	"github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/handler/dto"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// FeishuSystemAppInfoProvider supplies public non-secret platform Feishu app metadata.
type FeishuSystemAppInfoProvider interface {
	DatasourceAppInfo(ctx context.Context) types.DataSourceSystemAccountInfo
}

// DataSourceHandler handles HTTP requests for data source management
type DataSourceHandler struct {
	service       interfaces.DataSourceService
	kbService     interfaces.KnowledgeBaseService
	feishuAppInfo FeishuSystemAppInfoProvider
}

// NewDataSourceHandler creates a new data source handler
func NewDataSourceHandler(
	service interfaces.DataSourceService,
	kbService interfaces.KnowledgeBaseService,
) *DataSourceHandler {
	return &DataSourceHandler{
		service:   service,
		kbService: kbService,
	}
}

// WithFeishuSystemAppInfo attaches the optional platform Feishu app info provider.
func (h *DataSourceHandler) WithFeishuSystemAppInfo(provider FeishuSystemAppInfoProvider) *DataSourceHandler {
	h.feishuAppInfo = provider
	return h
}

// getTenantID safely extracts and validates tenant ID from context
// Returns 0 if tenant ID is not found (caller should return 401)
func (h *DataSourceHandler) getTenantID(c *gin.Context) uint64 {
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	return tenantID
}

// Data source settings contain connector credentials, so only the owning tenant can access them.
func (h *DataSourceHandler) getOwnedKnowledgeBase(
	ctx context.Context,
	tenantID uint64,
	kbID string,
) (*types.KnowledgeBase, int, string) {
	if kbID == "" {
		return nil, http.StatusBadRequest, "kb_id is required"
	}

	kb, err := h.kbService.GetKnowledgeBaseByID(types.WithLegacyKBAdminMetadata(ctx, kbID), kbID)
	if err != nil || kb == nil {
		return nil, http.StatusNotFound, "knowledge base not found"
	}

	if kb.TenantID != tenantID {
		return nil, http.StatusForbidden, "access denied"
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kbID); err != nil {
		return nil, http.StatusForbidden, err.Error()
	}

	return kb, http.StatusOK, ""
}

func (h *DataSourceHandler) getOwnedDataSource(
	ctx context.Context,
	tenantID uint64,
	id string,
) (*types.DataSource, int, string) {
	ds, err := h.service.GetDataSource(ctx, id)
	if err != nil {
		return nil, http.StatusNotFound, "data source not found"
	}

	if _, status, msg := h.getOwnedKnowledgeBase(ctx, tenantID, ds.KnowledgeBaseID); status != http.StatusOK {
		return nil, status, msg
	}

	return ds, http.StatusOK, ""
}

// Recovery controls may inspect source identity while its content is on HOLD.
// Historical diagnostics can contain titles or cursor resource IDs, so they
// require the normal live content check and never inherit that exception.
func (h *DataSourceHandler) sourceResponse(ctx context.Context, ds *types.DataSource) *dto.DataSourceResponse {
	response := dto.NewDataSourceResponse(ds)
	if ds != nil {
		if _, err := h.kbService.GetKnowledgeBaseByID(ctx, ds.KnowledgeBaseID); err != nil {
			response.RestrictSyncDiagnostics()
		}
	}
	return response
}

// CreateDataSource godoc
// @Summary Create a new data source
// @Description Create a new data source configuration for a knowledge base
// @Tags DataSource
// @Accept json
// @Produce json
// @Param request body types.DataSource true "Data source configuration"
// @Success 201 {object} types.DataSource
// @Failure 400 {object} map[string]string
// @Router /datasource [post]
func (h *DataSourceHandler) CreateDataSource(c *gin.Context) {
	ctx := c.Request.Context()

	// Extract tenant ID from context (set by auth middleware)
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: workspace context missing"})
		return
	}

	var input struct {
		types.DataSource
		Schedule *string `json:"sync_schedule"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	req := input.DataSource
	if input.Schedule == nil {
		req.SyncSchedule = datasource.DefaultSyncSchedule
	} else {
		req.SyncSchedule = *input.Schedule // Explicit empty retains manual-only sync.
	}
	if req.SyncMode == "" {
		req.SyncMode = types.SyncModeIncremental
	}

	if _, status, msg := h.getOwnedKnowledgeBase(ctx, tenantID, req.KnowledgeBaseID); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	// Enforce tenant isolation
	req.TenantID = tenantID

	ds, err := h.service.CreateDataSource(ctx, &req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusCreated, h.sourceResponse(ctx, ds))
}

// GetDataSource godoc
// @Summary Get a data source by ID
// @Description Retrieve a data source configuration by ID
// @Tags DataSource
// @Produce json
// @Param id path string true "Data source ID"
// @Success 200 {object} types.DataSource
// @Failure 404 {object} map[string]string
// @Router /datasource/{id} [get]
func (h *DataSourceHandler) GetDataSource(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	id := c.Param("id")

	ds, status, msg := h.getOwnedDataSource(ctx, tenantID, id)
	if status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	c.JSON(http.StatusOK, h.sourceResponse(ctx, ds))
}

// ListDataSources godoc
// @Summary List data sources for a knowledge base
// @Description List all data sources for a specific knowledge base
// @Tags DataSource
// @Produce json
// @Param kb_id query string true "Knowledge base ID"
// @Success 200 {object} []types.DataSource
// @Failure 400 {object} map[string]string
// @Router /datasource [get]
func (h *DataSourceHandler) ListDataSources(c *gin.Context) {
	ctx := c.Request.Context()

	// Extract tenant ID from context
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: workspace context missing"})
		return
	}

	kbID := c.Query("kb_id")
	if _, status, msg := h.getOwnedKnowledgeBase(ctx, tenantID, kbID); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}
	dataSources, err := h.service.ListDataSources(ctx, kbID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list data sources"})
		return
	}

	if dataSources == nil {
		dataSources = make([]*types.DataSource, 0)
	}
	responses := make([]*dto.DataSourceResponse, 0, len(dataSources))
	for _, ds := range dataSources {
		responses = append(responses, h.sourceResponse(ctx, ds))
	}
	c.JSON(http.StatusOK, responses)
}

// UpdateDataSource godoc
// @Summary Update a data source
// @Description Update an existing data source configuration
// @Tags DataSource
// @Accept json
// @Produce json
// @Param id path string true "Data source ID"
// @Param request body types.DataSource true "Updated configuration"
// @Success 200 {object} types.DataSource
// @Failure 400 {object} map[string]string
// @Router /datasource/{id} [put]
func (h *DataSourceHandler) UpdateDataSource(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	id := c.Param("id")

	var req types.DataSource
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	existing, status, msg := h.getOwnedDataSource(ctx, tenantID, id)
	if status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	req.ID = id
	req.TenantID = existing.TenantID
	req.KnowledgeBaseID = existing.KnowledgeBaseID
	ds, err := h.service.UpdateDataSource(ctx, &req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, h.sourceResponse(ctx, ds))
}

// DeleteDataSource godoc
// @Summary Delete a data source
// @Description Delete a data source (soft delete)
// @Tags DataSource
// @Param id path string true "Data source ID"
// @Success 204
// @Failure 404 {object} map[string]string
// @Router /datasource/{id} [delete]
func (h *DataSourceHandler) DeleteDataSource(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	id := c.Param("id")

	if _, status, msg := h.getOwnedDataSource(ctx, tenantID, id); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	if err := h.service.DeleteDataSource(ctx, id); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete data source"})
		return
	}

	c.Status(http.StatusNoContent)
}

// ValidateConnection godoc
// @Summary Test data source connection
// @Description Validate the connection to an external data source
// @Tags DataSource
// @Param id path string true "Data source ID"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Router /datasource/{id}/validate [post]
func (h *DataSourceHandler) ValidateConnection(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	id := c.Param("id")

	if _, status, msg := h.getOwnedDataSource(ctx, tenantID, id); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	if err := h.service.ValidateConnection(ctx, id); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "connected"})
}

// ValidateCredentials godoc
// @Summary Test connection with raw credentials (no persistence)
// @Description Validate connectivity to an external data source using type + credentials
//
//	without creating or updating any database records.
//	Used by the frontend "Test Connection" button during data source creation.
//
// @Tags DataSource
// @Accept json
// @Produce json
// @Param request body object true "type and credentials"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Router /datasource/validate-credentials [post]
func (h *DataSourceHandler) ValidateCredentials(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	var req struct {
		Type        string                 `json:"type" binding:"required"`
		Credentials map[string]interface{} `json:"credentials" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: type and credentials are required"})
		return
	}

	if err := h.service.ValidateCredentials(ctx, req.Type, req.Credentials); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "connected"})
}

// @Summary List available resources in data source
// @Description List resources available for sync in the external system. Pass parent_id to lazily load the direct children of a resource (used for large hierarchical sources such as Feishu wiki).
// @Tags DataSource
// @Produce json
// @Param id path string true "Data source ID"
// @Param parent_id query string false "Parent resource ExternalID; empty lists the top level"
// @Param paged query boolean false "Opt in to a resource page envelope (Confluence)"
// @Param limit query int false "Root page size, default 50, maximum 100"
// @Param cursor query string false "Opaque continuation bound to the same parent and search"
// @Param reveal_id query string false "Reveal the ancestor path of a selected Confluence page"
// @Param q query string false "Space name search (paged root listing only)"
// @Param space_key query string false "Server/DC space key hint for paged child lookup; verified upstream"
// @Success 200 {object} []types.Resource
// @Failure 400 {object} map[string]string
// @Router /datasource/{id}/resources [get]
func (h *DataSourceHandler) ListAvailableResources(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	id := c.Param("id")
	parentID := c.Query("parent_id")

	if _, status, msg := h.getOwnedDataSource(ctx, tenantID, id); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	if c.Query("paged") == "true" {
		limit := 50
		if raw := c.Query("limit"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil || parsed < 1 || parsed > 100 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be between 1 and 100"})
				return
			}
			limit = parsed
		}
		query, cursor := strings.TrimSpace(c.Query("q")), c.Query("cursor")
		spaceKey, revealID := c.Query("space_key"), c.Query("reveal_id")
		if len(parentID) > 256 || len(spaceKey) > 256 || len(revealID) > 256 || len(query) > 256 ||
			len(cursor) > 4096 ||
			parentID != "" && query != "" ||
			revealID != "" && (parentID != "" || query != "" || cursor != "") {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid resource page options"})
			return
		}
		page, err := h.service.ListAvailableResourcePage(
			ctx,
			id,
			types.ResourceListOptions{
				ParentID: parentID,
				SpaceKey: spaceKey,
				RevealID: revealID,
				Query:    query,
				Cursor:   cursor,
				Limit:    limit,
			},
		)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if page.Items == nil {
			page.Items = []types.Resource{}
		}
		c.JSON(http.StatusOK, page)
		return
	}
	resources, err := h.service.ListAvailableResources(ctx, id, parentID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if resources == nil {
		resources = make([]types.Resource, 0)
	}
	c.JSON(http.StatusOK, resources)
}

// @Summary Resolve resource ancestors
// @Description Resolve the ancestor ExternalIDs that must be expanded to reveal the given (possibly deeply nested) resources in a lazily-loaded picker. Used to restore an existing selection when editing a data source.
// @Tags DataSource
// @Accept json
// @Produce json
// @Param id path string true "Data source ID"
// @Param request body resolveAncestorsRequest true "Resource IDs to resolve"
// @Success 200 {object} map[string][]string
// @Failure 400 {object} map[string]string
// @Router /datasource/{id}/resource-ancestors [post]
func (h *DataSourceHandler) ResolveResourceAncestors(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	id := c.Param("id")

	if _, status, msg := h.getOwnedDataSource(ctx, tenantID, id); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	var req resolveAncestorsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ancestors, err := h.service.ResolveResourceAncestors(ctx, id, req.ResourceIDs)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if ancestors == nil {
		ancestors = make([]string, 0)
	}
	c.JSON(http.StatusOK, gin.H{"ancestors": ancestors})
}

// resolveAncestorsRequest is the body for ResolveResourceAncestors.
type resolveAncestorsRequest struct {
	ResourceIDs []string `json:"resource_ids"`
}

// ResolveResources godoc
// @Summary Resolve explicitly named resources
// @Description Resolve wiki space/node targets a user explicitly named (link or token), or restore
// @Description previously saved resource IDs. Only the named targets are read; the platform
// @Description application's other reachable spaces are never listed. Requires a Feishu wiki
// @Description source bound to the platform-managed application.
// @Tags DataSource
// @Accept json
// @Produce json
// @Param id path string true "Data source ID"
// @Param request body types.ResourceTargetRequest true "Either input (link/token) or resource_ids"
// @Success 200 {object} types.ResourceTargetResolution
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Router /datasource/{id}/resources/resolve [post]
func (h *DataSourceHandler) ResolveResources(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	id := c.Param("id")
	if _, status, msg := h.getOwnedDataSource(ctx, tenantID, id); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	var req types.ResourceTargetRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	// Bound the input before it reaches the connector so an oversized paste is
	// rejected by the handler, not carried through the service layer. The
	// connector applies the same shared limits, so the two cannot disagree.
	if len(req.Input) > datasource.MaxResolveResourceInputLength ||
		len(req.ResourceIDs) > datasource.MaxResolveResourceTargets {
		c.JSON(http.StatusBadRequest, gin.H{"error": "target request too large"})
		return
	}

	resolution, err := h.service.ResolveResourceTargets(ctx, id, req)
	if err != nil {
		c.JSON(resourceTargetErrorStatus(err), gin.H{
			"error":  publicResourceTargetMessage(err),
			"reason": datasource.ResourceTargetReason(err),
		})
		return
	}
	if resolution == nil {
		resolution = &types.ResourceTargetResolution{}
	}
	if resolution.Resources == nil {
		resolution.Resources = []types.Resource{}
	}
	c.JSON(http.StatusOK, resolution)
}

// resourceTargetErrorStatus maps a resolution failure onto an HTTP status
// without leaking provider or credential detail.
func resourceTargetErrorStatus(err error) int {
	reason := datasource.ResourceTargetReason(err)
	switch {
	case errors.Is(err, datasource.ErrResourceTargetQueryAmbiguous),
		errors.Is(err, datasource.ErrResourceTargetInvalid),
		reason == "invalid":
		return http.StatusBadRequest
	case errors.Is(err, datasource.ErrResourceTargetModeUnsupported),
		errors.Is(err, datasource.ErrResourceTargetUnavailable),
		reason == "forbidden", reason == "not_found":
		return http.StatusForbidden
	case errors.Is(err, core.ErrSystemFeishuAppNotConfigured),
		errors.Is(err, core.ErrSystemFeishuAppDisabled),
		errors.Is(err, core.ErrSystemFeishuAppUnavailable),
		errors.Is(err, core.ErrWikiIdentityUnconfirmed):
		return http.StatusServiceUnavailable
	case errors.Is(err, datasource.ErrDataSourceNotFound):
		return http.StatusNotFound
	default:
		return http.StatusBadRequest
	}
}

// publicResourceTargetMessage returns a stable, non-secret message. Provider
// messages can contain tokens or internal IDs, so they are not echoed.
func publicResourceTargetMessage(err error) string {
	switch {
	case errors.Is(err, datasource.ErrResourceTargetQueryAmbiguous):
		return "provide exactly one of input or resource_ids"
	case errors.Is(err, datasource.ErrResourceTargetModeUnsupported):
		return "target resolution requires a Feishu wiki data source bound to the platform application"
	case errors.Is(err, core.ErrSystemFeishuAppNotConfigured):
		return "platform Feishu application is not configured"
	case errors.Is(err, core.ErrSystemFeishuAppDisabled):
		return "platform Feishu application is disabled for data sources"
	case errors.Is(err, core.ErrSystemFeishuAppUnavailable):
		return "platform Feishu application is unavailable"
	case errors.Is(err, core.ErrWikiIdentityUnconfirmed):
		return "the provider returned an unconfirmed identity for the target"
	case datasource.ResourceTargetReason(err) == "invalid":
		return "the target is not a valid Feishu wiki space or node link"
	case datasource.ResourceTargetReason(err) != "":
		return "the target is unavailable to the platform application"
	default:
		return "failed to resolve the target"
	}
}

// ManualSync godoc
// @Summary Trigger immediate sync
// @Description Trigger an immediate sync for a data source
// @Tags DataSource
// @Param id path string true "Data source ID"
// @Success 200 {object} types.SyncLog
// @Failure 400 {object} map[string]string
// @Router /datasource/{id}/sync [post]
func (h *DataSourceHandler) ManualSync(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	id := c.Param("id")

	if _, status, msg := h.getOwnedDataSource(ctx, tenantID, id); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	syncLog, err := h.service.ManualSync(ctx, id)
	if err != nil {
		if writeSyncAdmissionFailure(c, err) {
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, syncLog)
}

// PauseDataSource godoc
// @Summary Pause data source
// @Description Pause a data source's scheduled syncs
// @Tags DataSource
// @Param id path string true "Data source ID"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Router /datasource/{id}/pause [post]
func (h *DataSourceHandler) PauseDataSource(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	id := c.Param("id")

	if _, status, msg := h.getOwnedDataSource(ctx, tenantID, id); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	if err := h.service.PauseDataSource(ctx, id); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "paused"})
}

// ResumeDataSource godoc
// @Summary Resume data source
// @Description Resume a paused data source
// @Tags DataSource
// @Param id path string true "Data source ID"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Router /datasource/{id}/resume [post]
func (h *DataSourceHandler) ResumeDataSource(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	id := c.Param("id")

	if _, status, msg := h.getOwnedDataSource(ctx, tenantID, id); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	if err := h.service.ResumeDataSource(ctx, id); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "active"})
}

// GetSyncLogs godoc
// @Summary Get sync logs
// @Description Retrieve sync history for a data source
// @Tags DataSource
// @Produce json
// @Param id path string true "Data source ID"
// @Param limit query int false "Limit (default: 10)"
// @Param offset query int false "Offset (default: 0)"
// @Success 200 {object} []types.SyncLog
// @Failure 400 {object} map[string]string
// @Router /datasource/{id}/logs [get]
func (h *DataSourceHandler) GetSyncLogs(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	id := c.Param("id")

	ds, status, msg := h.getOwnedDataSource(ctx, tenantID, id)
	if status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	if _, err := h.kbService.GetKnowledgeBaseByID(ctx, ds.KnowledgeBaseID); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "source diagnostics require verified access"})
		return
	}

	limit := 10
	offset := 0

	if l := c.Query("limit"); l != "" {
		v, err := strconv.Atoi(l)
		if err != nil || v <= 0 || v > maxListPageSize {
			c.JSON(
				http.StatusBadRequest,
				gin.H{"error": "limit must be between 1 and " + strconv.Itoa(maxListPageSize)},
			)
			return
		}
		limit = v
	}

	if o := c.Query("offset"); o != "" {
		if v, err := strconv.Atoi(o); err == nil && v >= 0 {
			offset = v
		}
	}

	logs, err := h.service.GetSyncLogs(ctx, id, limit, offset)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if logs == nil {
		logs = make([]*types.SyncLog, 0)
	}
	c.JSON(http.StatusOK, logs)
}

// GetSyncLog godoc
// @Summary Get specific sync log
// @Description Retrieve a specific sync log entry
// @Tags DataSource
// @Produce json
// @Param log_id path string true "Sync log ID"
// @Success 200 {object} types.SyncLog
// @Failure 404 {object} map[string]string
// @Router /datasource/logs/{log_id} [get]
func (h *DataSourceHandler) GetSyncLog(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}

	logID := c.Param("log_id")

	log, err := h.service.GetSyncLog(ctx, logID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "sync log not found"})
		return
	}

	ds, status, msg := h.getOwnedDataSource(ctx, tenantID, log.DataSourceID)
	if status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	if _, err := h.kbService.GetKnowledgeBaseByID(ctx, ds.KnowledgeBaseID); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "source diagnostics require verified access"})
		return
	}
	c.JSON(http.StatusOK, log)
}

// GetAvailableConnectors godoc
// @Summary Get available connectors
// @Description Get list of available data source connectors
// @Tags DataSource
// @Produce json
// @Success 200 {object} []datasource.ConnectorMetadata
// @Router /datasource/types [get]
func (h *DataSourceHandler) GetAvailableConnectors(c *gin.Context) {
	var feishuInfo *types.DataSourceSystemAccountInfo
	if h.feishuAppInfo != nil {
		info := h.feishuAppInfo.DatasourceAppInfo(c.Request.Context())
		feishuInfo = &info
	}
	connectors := datasource.ListAvailableConnectors()
	for i := range connectors {
		switch connectors[i].Type {
		case types.ConnectorTypeConfluence:
			info := confluence.BuiltinProfileInfo()
			connectors[i].SystemAccount = &info
		case types.ConnectorTypeFeishu, types.ConnectorTypeFeishuDrive:
			if feishuInfo != nil {
				info := *feishuInfo
				connectors[i].SystemAccount = &info
			}
		}
	}
	c.JSON(http.StatusOK, connectors)
}
