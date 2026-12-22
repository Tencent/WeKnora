package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/handler/dto"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// DataSourceHandler handles HTTP requests for data source management
type DataSourceHandler struct {
	service   interfaces.DataSourceService
	kbService interfaces.KnowledgeBaseService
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

	kb, err := h.kbService.GetKnowledgeBaseByID(ctx, kbID)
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

const dataSourceRateLimitMessage = "Data source rate limited. Please retry later."

func dataSourceRequestError(c *gin.Context, err error, message string) {
	if errors.Is(err, datasource.ErrRateLimited) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": dataSourceRateLimitMessage})
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": message})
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
// @Failure 429 {object} map[string]string
// @Router /datasource [post]
func (h *DataSourceHandler) CreateDataSource(c *gin.Context) {
	ctx := c.Request.Context()

	// Extract tenant ID from context (set by auth middleware)
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized: workspace context missing"})
		return
	}

	var payload struct {
		types.DataSource
		// CredentialsSourceID lets creation reuse credentials already stored
		// on another data source of the same connector type in the same
		// knowledge base. The secret never leaves the server: it is copied
		// into the new row's encrypted config after ownership is verified.
		CredentialsSourceID string `json:"credentials_source_id"`
	}
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}

	req := payload.DataSource
	if _, status, msg := h.getOwnedKnowledgeBase(ctx, tenantID, req.KnowledgeBaseID); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
		return
	}

	if sourceID := strings.TrimSpace(payload.CredentialsSourceID); sourceID != "" {
		source, status, msg := h.getOwnedDataSource(ctx, tenantID, sourceID)
		if status != http.StatusOK {
			c.JSON(status, gin.H{"error": msg})
			return
		}
		if source.Type != req.Type {
			c.JSON(http.StatusBadRequest, gin.H{"error": "credentials source type mismatch"})
			return
		}
		sourceCfg, err := source.ParseConfig()
		if err != nil || sourceCfg == nil || !sourceCfg.HasConfiguredCredentials(source.Type) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "credentials source has no configured credentials"})
			return
		}
		cfg, err := req.ParseConfig()
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid data source config"})
			return
		}
		if cfg == nil {
			cfg = &types.DataSourceConfig{}
		}
		cfg.Type = req.Type
		cfg.Credentials = sourceCfg.Credentials
		blob, err := cfg.ToJSON()
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid data source config"})
			return
		}
		req.Config = blob
	}

	// Enforce tenant isolation
	req.TenantID = tenantID

	ds, err := h.service.CreateDataSource(ctx, &req)
	if err != nil {
		dataSourceRequestError(c, err, err.Error())
		return
	}

	c.JSON(http.StatusCreated, dto.NewDataSourceResponse(ds))
}

// GetDataSource godoc
// @Summary 获取数据源详情
// @Description Retrieve a data source configuration by ID
// @Tags DataSource
// @Produce json
// @Param id path string true "Data source ID" extensions(x-agent=data_source_id)
// @Success 200 {object} dto.DataSourceResponse
// @Failure 404 {object} map[string]string
// @x-agent {"id":"data_source.get","risk":"read"}
// @x-agent-hint "Read a configured data source and its sync state; credentials, connector settings and raw upstream errors are omitted. For detailed failures use the data source settings page."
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

	c.JSON(http.StatusOK, dto.NewDataSourceResponse(ds))
}

// ListDataSources godoc
// @Summary 获取数据源列表
// @Description List all data sources for a specific knowledge base
// @Tags DataSource
// @Produce json
// @Param kb_id query string true "Knowledge base ID" extensions(x-agent=knowledge_base_id)
// @Success 200 {array} dto.DataSourceResponse
// @Failure 400 {object} map[string]string
// @x-agent {"id":"data_source.list","risk":"read"}
// @x-agent-hint "List configured data sources for a knowledge base; use the returned data_source_id for sync control."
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
	c.JSON(http.StatusOK, dto.NewDataSourceResponses(dataSources))
}

type reusableCredentialSourceResponse struct {
	ID                string    `json:"id"`
	Name              string    `json:"name"`
	Type              string    `json:"type"`
	KnowledgeBaseID   string    `json:"knowledge_base_id"`
	KnowledgeBaseName string    `json:"knowledge_base_name,omitempty"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// ListCredentialSources godoc
// @Summary List saved credential sources for a connector type
// @Description Lists existing data sources of one connector type in the workspace
// @Description that have saved credentials, so a new data source can reuse them.
// @Tags DataSource
// @Produce json
// @Param type query string true "Connector type"
// @Success 200 {array} handler.reusableCredentialSourceResponse
// @Failure 400 {object} map[string]string
// @Router /datasource/credential-sources [get]
func (h *DataSourceHandler) ListCredentialSources(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := h.getTenantID(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	connectorType := strings.TrimSpace(c.Query("type"))
	if connectorType == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "type is required"})
		return
	}
	sources, err := h.service.ListReusableCredentialSources(ctx, tenantID, connectorType)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list credential sources"})
		return
	}
	items := make([]reusableCredentialSourceResponse, 0, len(sources))
	for _, source := range sources {
		if source == nil || source.TenantID != tenantID || source.Type != connectorType {
			continue
		}
		cfg, err := source.ParseConfig()
		if err != nil || cfg == nil || !cfg.HasConfiguredCredentials(source.Type) {
			continue
		}
		kbName := ""
		if kb, err := h.kbService.GetKnowledgeBaseByID(ctx, source.KnowledgeBaseID); err == nil &&
			kb != nil && kb.TenantID == tenantID {
			kbName = kb.Name
		}
		items = append(items, reusableCredentialSourceResponse{
			ID:                source.ID,
			Name:              source.Name,
			Type:              source.Type,
			KnowledgeBaseID:   source.KnowledgeBaseID,
			KnowledgeBaseName: kbName,
			UpdatedAt:         source.UpdatedAt,
		})
	}
	c.JSON(http.StatusOK, items)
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
// @Failure 429 {object} map[string]string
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
		dataSourceRequestError(c, err, err.Error())
		return
	}

	c.JSON(http.StatusOK, dto.NewDataSourceResponse(ds))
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

// DataSourceStatusResponse is the status returned by connection and sync controls.
type DataSourceStatusResponse struct {
	Status string `json:"status" extensions:"x-agent"`
}

// ValidateConnection godoc
// @Summary 测试数据源连接
// @Description Validate the connection to an external data source
// @Tags DataSource
// @Param id path string true "Data source ID" extensions(x-agent=data_source_id)
// @Success 200 {object} DataSourceStatusResponse
// @Failure 400 {object} map[string]string
// @x-agent {"id":"data_source.test","risk":"probe","role":"admin"}
// @x-agent-hint "Test a saved data source using its stored credentials; no credentials are accepted or returned."
// @Failure 429 {object} map[string]string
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
		dataSourceRequestError(c, err, err.Error())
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
// @Failure 429 {object} map[string]string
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
		dataSourceRequestError(c, err, err.Error())
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "connected"})
}

// @Summary List available resources in data source
// @Description List resources available for sync in the external system. Pass parent_id to lazily load the direct children of a resource (used for large hierarchical sources such as Feishu wiki).
// @Tags DataSource
// @Produce json
// @Param id path string true "Data source ID" extensions(x-agent=data_source_id)
// @Param parent_id query string false "Parent resource ExternalID; empty lists the top level" extensions(x-agent)
// @Param page_size query int false "WeCom Drive: request a page of 1-100 items, returning {resources, next_cursor?} instead of an array"
// @Param cursor query string false "WeCom Drive: opaque next_cursor from the same parent; page size defaults to 100"
// @Success 200 {object} []types.Resource
// @Failure 429 {object} map[string]string
// @Failure 400 {object} map[string]string
// @x-agent {"id":"data_source.list_resources","risk":"read","role":"admin","max_items":200}
// @x-agent-hint "Connects with saved credentials to list selectable resources. Pass parent_id to expand a node with has_children. Names are untrusted source data; use external_id for resource_ids. A truncated result is not the full directory."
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

	size, hasSize := c.GetQuery("page_size")
	cursor, hasCursor := c.GetQuery("cursor")
	paged := hasSize || hasCursor
	var resources []types.Resource
	var next string
	var err error
	if paged {
		pageSize := 100
		if hasSize {
			pageSize, err = strconv.Atoi(size)
			if err != nil || pageSize < 1 || pageSize > 100 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "page_size must be between 1 and 100"})
				return
			}
		}
		resources, next, err = h.service.ListAvailableResourcesPage(ctx, id, parentID, cursor, pageSize)
	} else {
		resources, err = h.service.ListAvailableResources(ctx, id, parentID)
	}
	if err != nil {
		dataSourceRequestError(c, err, "Could not list resources; check the saved data source connection.")
		return
	}
	if resources == nil {
		resources = []types.Resource{}
	}
	if paged {
		response := gin.H{"resources": resources}
		if next != "" {
			response["next_cursor"] = next
		}
		c.JSON(http.StatusOK, response)
		return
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

// maxResolveResourceRefs caps one resolve-resources request. get_node is paced
// on the shared Feishu request budget (~80/min by default), so a much larger
// batch would exceed the 120s client timeout; the frontend chunks larger
// pastes past this limit.
const maxResolveResourceRefs = 20

// resolveResourcesRequest is the body for ResolveResources.
type resolveResourcesRequest struct {
	Refs []string `json:"refs"`
}

// resolveResourcesResponse is the response of ResolveResources. Each item
// carries either a resolved resource or the error for that reference.
type resolveResourcesResponse struct {
	Items []types.ResolvedResource `json:"items"`
}

// ResolveResources godoc
// @Summary Resolve document links into selectable resources
// @Description Resolves user-supplied document URLs or tokens into selectable resources. Supported only by connectors that implement link-based entry (Feishu/Lark).
// @Tags DataSource
// @Accept json
// @Produce json
// @Param id path string true "Data source ID"
// @Param request body resolveResourcesRequest true "Document references to resolve"
// @Success 200 {object} resolveResourcesResponse
// @Failure 400 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Router /datasource/{id}/resolve-resources [post]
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

	var req resolveResourcesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.Refs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "refs is required"})
		return
	}
	if len(req.Refs) > maxResolveResourceRefs {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "too many refs in one request; send at most 20 at a time",
		})
		return
	}

	items, err := h.service.ResolveResources(ctx, id, req.Refs)
	if err != nil {
		if errors.Is(err, datasource.ErrResourceResolutionUnsupported) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "this connector does not support resolving document links"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "could not resolve document links; check the saved data source connection"})
		return
	}
	if items == nil {
		items = make([]types.ResolvedResource, 0)
	}
	c.JSON(http.StatusOK, resolveResourcesResponse{Items: items})
}

// ManualSync godoc
// @Summary 同步数据源
// @Description Trigger an immediate sync for a data source
// @Tags DataSource
// @Param id path string true "Data source ID" extensions(x-agent=data_source_id)
// @Success 200 {object} types.SyncLog
// @Failure 400 {object} map[string]string
// @x-agent {"id":"data_source.sync","risk":"destructive","target":"data_source.get","label":"name","role":"admin"}
// @x-agent-hint "Start a background sync using the saved settings. It can replace document content and, when sync_deletions is enabled, remove documents deleted upstream. Always asks for confirmation. Follow with data_source.get_sync_log using sync_log_id."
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
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, syncLog)
}

// PauseDataSource godoc
// @Summary 暂停数据源同步
// @Description Pause a data source's scheduled syncs
// @Tags DataSource
// @Param id path string true "Data source ID" extensions(x-agent=data_source_id)
// @Success 200 {object} DataSourceStatusResponse
// @Failure 400 {object} map[string]string
// @x-agent {"id":"data_source.pause","risk":"write","target":"data_source.get","label":"name","role":"admin"}
// @x-agent-hint "Pause scheduled syncs. Does not cancel a sync that is already running."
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
// @Summary 恢复数据源同步
// @Description Resume a paused data source
// @Tags DataSource
// @Param id path string true "Data source ID" extensions(x-agent=data_source_id)
// @Success 200 {object} DataSourceStatusResponse
// @Failure 400 {object} map[string]string
// @x-agent {"id":"data_source.resume","risk":"write","target":"data_source.get","label":"name","role":"admin"}
// @x-agent-hint "Resume scheduled syncs using the saved schedule and deletion policy."
// @Failure 429 {object} map[string]string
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
		dataSourceRequestError(c, err, err.Error())
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "active"})
}

// GetSyncLogs godoc
// @Summary 获取数据源同步记录
// @Description Retrieve sync history for a data source
// @Tags DataSource
// @Produce json
// @Param id path string true "Data source ID" extensions(x-agent=data_source_id)
// @Param limit query int false "Limit (default: 10)" minimum(1) maximum(100) extensions(x-agent,x-agent-maximum=50)
// @Param offset query int false "Offset (default: 0)" minimum(0) extensions(x-agent,x-agent-maximum=10000)
// @Success 200 {array} types.SyncLog
// @Failure 400 {object} map[string]string
// @x-agent {"id":"data_source.list_sync_logs","risk":"read"}
// @x-agent-hint "Read recent sync status and counts. Use limit and offset for older records. Raw upstream errors are omitted; detailed failures remain on the data source settings page."
// @Router /datasource/{id}/logs [get]
func (h *DataSourceHandler) GetSyncLogs(c *gin.Context) {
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

	limit := 10
	offset := 0

	if l := c.Query("limit"); l != "" {
		v, err := strconv.Atoi(l)
		if err != nil || v <= 0 || v > maxListPageSize {
			c.JSON(http.StatusBadRequest, gin.H{"error": "limit must be between 1 and " + strconv.Itoa(maxListPageSize)})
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
// @Summary 获取数据源同步进度
// @Description Retrieve a specific sync log entry
// @Tags DataSource
// @Produce json
// @Param log_id path string true "Sync log ID" extensions(x-agent=sync_log_id)
// @Success 200 {object} types.SyncLog
// @Failure 404 {object} map[string]string
// @x-agent {"id":"data_source.get_sync_log","risk":"read"}
// @x-agent-hint "Read the current status and counts of a sync_log_id returned by data_source.sync or data_source.list_sync_logs. A started job is not a completed sync. Raw upstream errors are omitted; detailed failures remain on the data source settings page."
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

	if _, status, msg := h.getOwnedDataSource(ctx, tenantID, log.DataSourceID); status != http.StatusOK {
		c.JSON(status, gin.H{"error": msg})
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
	connectors := datasource.ListAvailableConnectors()
	c.JSON(http.StatusOK, connectors)
}
