package handler

import (
	stderrors "errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/handler/dto"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

// DataSourceCredentialsHandler handles credentials for data source
// connectors via the dedicated /credentials subresource.
//
// Unlike the other three resources (MCP / Model / WebSearch), DataSource
// credentials are a per-connector atomic map — there's no individual-field
// PUT or DELETE because half-configured connector auth doesn't work. So we
// expose a single logical field "credentials": GET returns whether anything
// is stored, PUT replaces the whole map, DELETE wipes it.
type DataSourceCredentialsHandler struct {
	service   interfaces.DataSourceService
	kbService interfaces.KnowledgeBaseService
}

func NewDataSourceCredentialsHandler(
	service interfaces.DataSourceService,
	kbService interfaces.KnowledgeBaseService,
) *DataSourceCredentialsHandler {
	return &DataSourceCredentialsHandler{service: service, kbService: kbService}
}

// ownDataSource is the same tenant-isolation check used in datasource.go,
// duplicated here to avoid coupling the two handlers via internal helpers.
func (h *DataSourceCredentialsHandler) ownDataSource(c *gin.Context) (*types.DataSource, bool) {
	ctx := c.Request.Context()
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if tenantID == 0 {
		c.Error(errors.NewBadRequestError("Workspace ID cannot be empty"))
		return nil, false
	}
	id := c.Param("id")
	ds, err := h.service.GetDataSource(ctx, id)
	if err != nil || ds == nil {
		c.Error(errors.NewNotFoundError("data source not found"))
		return nil, false
	}
	kb, err := h.kbService.GetKnowledgeBaseByID(ctx, ds.KnowledgeBaseID)
	if err != nil || kb == nil || kb.TenantID != tenantID {
		c.Error(errors.NewNotFoundError("data source not found"))
		return nil, false
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, ds.KnowledgeBaseID); err != nil {
		_ = c.Error(err)
		return nil, false
	}
	return ds, true
}

type dataSourceCredentialsPutRequest struct {
	Credentials map[string]interface{} `json:"credentials"`
	// An older server rejects this shape rather than sending the new headers
	// to the previously saved destination.
	RSSUpdate *struct {
		Source      types.DataSource `json:"source"`
		AuthHeaders string           `json:"auth_headers" binding:"required"`
	} `json:"rss_update"`
}

// Put godoc
// @Summary      设置数据源凭据
// @Description  整体写入非空 credentials 映射。RSS 可改用 rss_update 一次校验并保存订阅设置和新请求头。
// @Tags         数据源
// @Accept       json
// @Produce      json
// @Param        id       path      string                  true  "数据源 ID"
// @Param        request  body      map[string]interface{}  true  "credentials 或 rss_update（source、auth_headers）"
// @Success      200      {object}  handler.DataResponse{data=dto.CredentialsResponse}  "写入后的凭据状态"
// @Failure      400      {object}  errors.AppError         "请求参数错误"
// @Failure      404      {object}  errors.AppError         "数据源不存在"
// @Failure      429      {object}  errors.AppError         "数据源请求频率受限"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /datasource/{id}/credentials [put]
func (h *DataSourceCredentialsHandler) Put(c *gin.Context) {
	ds, ok := h.ownDataSource(c)
	if !ok {
		return
	}
	var req dataSourceCredentialsPutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	ctx := c.Request.Context()
	var updated *types.DataSource
	var err error
	if edit := req.RSSUpdate; edit != nil {
		if len(req.Credentials) != 0 || ds.Type != types.ConnectorTypeRSS || edit.Source.Type != ds.Type {
			_ = c.Error(errors.NewBadRequestError("invalid RSS credential update"))
			return
		}
		// Never copy identity, worker state or deletion fields from the editor.
		source := &types.DataSource{
			ID: ds.ID, TenantID: ds.TenantID, KnowledgeBaseID: ds.KnowledgeBaseID, Type: ds.Type,
			Name: edit.Source.Name, Config: edit.Source.Config, Status: edit.Source.Status,
			SyncSchedule: edit.Source.SyncSchedule, SyncMode: edit.Source.SyncMode,
			ConflictStrategy: edit.Source.ConflictStrategy, SyncDeletions: edit.Source.SyncDeletions,
		}
		updated, err = h.service.UpdateRSSDataSource(ctx, source, edit.AuthHeaders)
	} else if len(req.Credentials) == 0 {
		c.Error(errors.NewBadRequestError(
			"credentials map must be non-empty; to remove credentials use DELETE /credentials/credentials"))
		return
	} else {
		updated, err = h.service.UpdateDataSourceCredentials(ctx, ds.ID, req.Credentials)
	}
	if stderrors.Is(err, datasource.ErrRateLimited) {
		_ = c.Error(errors.NewTooManyRequestsError(dataSourceRateLimitMessage))
		return
	}
	if err != nil {
		logger.ErrorWithFields(c.Request.Context(), err, map[string]interface{}{
			"data_source_id": secutils.SanitizeForLog(ds.ID),
		})
		c.Error(errors.NewBadRequestError("failed to update credentials: " + err.Error()))
		return
	}
	configured := false
	if parsed, err := updated.ParseConfig(); err == nil && parsed != nil {
		configured = parsed.HasConfiguredCredentials(updated.Type)
	}
	resp := dto.CredentialsResponse{
		Fields: map[string]dto.CredentialFieldMetadata{
			"credentials": {Configured: configured},
		},
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": resp})
}

// DeleteField godoc
// @Summary      清除数据源凭据
// @Description  清除整个凭据映射；当前仅支持 field=credentials
// @Tags         数据源
// @Produce      json
// @Param        id     path      string  true  "数据源 ID"
// @Param        field  path      string  true  "字段名（credentials）"
// @Success      204
// @Failure      400  {object}  errors.AppError  "字段名非法"
// @Failure      404  {object}  errors.AppError  "数据源不存在"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /datasource/{id}/credentials/{field} [delete]
func (h *DataSourceCredentialsHandler) DeleteField(c *gin.Context) {
	ds, ok := h.ownDataSource(c)
	if !ok {
		return
	}
	field := c.Param("field")
	if field != "credentials" {
		c.Error(errors.NewBadRequestError("unknown credential field: " + secutils.SanitizeForLog(field)))
		return
	}
	if err := h.service.ClearDataSourceCredentials(c.Request.Context(), ds.ID); err != nil {
		logger.ErrorWithFields(c.Request.Context(), err, map[string]interface{}{
			"data_source_id": secutils.SanitizeForLog(ds.ID),
		})
		c.Error(errors.NewInternalServerError("failed to clear credentials: " + err.Error()))
		return
	}
	c.Status(http.StatusNoContent)
}
