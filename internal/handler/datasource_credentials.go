package handler

import (
	goerrors "errors"
	"net/http"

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
	sources *DataSourceHandler
}

func NewDataSourceCredentialsHandler(
	service interfaces.DataSourceService,
	kbService interfaces.KnowledgeBaseService,
) *DataSourceCredentialsHandler {
	return &DataSourceCredentialsHandler{sources: NewDataSourceHandler(service, kbService)}
}

func (h *DataSourceCredentialsHandler) ownDataSource(c *gin.Context) (*types.DataSource, bool) {
	ctx := c.Request.Context()
	caller := types.CallerFromContext(ctx)
	if caller.TenantID == 0 {
		c.Error(errors.NewBadRequestError("Workspace ID cannot be empty"))
		return nil, false
	}
	// A resource's execution tenant cannot authorize credential changes.
	if executionTenant, _ := types.TenantIDFromContext(ctx); executionTenant != caller.TenantID {
		c.Error(errors.NewForbiddenError("access denied"))
		return nil, false
	}
	ds, err := h.sources.service.GetDataSource(ctx, c.Param("id"))
	if err != nil || ds == nil || ds.TenantID != caller.TenantID {
		c.Error(errors.NewNotFoundError("data source not found"))
		return nil, false
	}
	_, status, _ := h.sources.getOwnedKnowledgeBase(ctx, caller.TenantID, ds.KnowledgeBaseID)
	switch status {
	case http.StatusOK:
		return ds, true
	case http.StatusForbidden:
		c.Error(errors.NewForbiddenError("access denied"))
	default:
		c.Error(errors.NewNotFoundError("data source not found"))
	}
	return nil, false
}

type dataSourceCredentialsPutRequest struct {
	Credentials map[string]interface{} `json:"credentials" binding:"required"`
}

// Put godoc
// @Summary      设置数据源凭据
// @Description  整体写入 credentials 映射，必须非空
// @Tags         数据源
// @Accept       json
// @Produce      json
// @Param        id       path      string                  true  "数据源 ID"
// @Param        request  body      map[string]interface{}  true  "{credentials: {字段: 值}}（必须非空）"
// @Success      200      {object}  handler.DataResponse{data=dto.CredentialsResponse}  "写入后的凭据状态"
// @Failure      400      {object}  errors.AppError         "请求参数错误"
// @Failure      403      {object}  errors.AppError         "无权管理此数据源凭据"
// @Failure      404      {object}  errors.AppError         "数据源不存在"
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
	if len(req.Credentials) == 0 {
		c.Error(errors.NewBadRequestError(
			"credentials map must be non-empty; to remove credentials use DELETE /credentials/credentials"))
		return
	}
	updated, err := h.sources.service.UpdateDataSourceCredentials(c.Request.Context(), ds.ID, req.Credentials)
	if goerrors.Is(err, types.ErrDataSourceSettingsConflict) {
		c.Error(errors.NewConflictError(err.Error()))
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
// @Failure      403  {object}  errors.AppError  "无权管理此数据源凭据"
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
	if err := h.sources.service.ClearDataSourceCredentials(c.Request.Context(), ds.ID); err != nil {
		if goerrors.Is(err, types.ErrDataSourceSettingsConflict) {
			c.Error(errors.NewConflictError(err.Error()))
			return
		}
		logger.ErrorWithFields(c.Request.Context(), err, map[string]interface{}{
			"data_source_id": secutils.SanitizeForLog(ds.ID),
		})
		c.Error(errors.NewInternalServerError("failed to clear credentials: " + err.Error()))
		return
	}
	c.Status(http.StatusNoContent)
}
