package handler

import (
	stderrors "errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/handler/dto"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

// MCPCredentialsHandler handles secret credentials for MCP services via a
// dedicated subresource (/mcp-services/{id}/credentials). Splitting this out
// of UpdateMCPService delivers three concrete benefits:
//
//  1. The main MCP PUT body never carries secrets — eliminating the
//     "masked-value round-trip overwrites stored secret" class of bug at the
//     contract level rather than via runtime preserve-on-redacted defenses.
//
//  2. Saving the MCP edit dialog (changing timeout / enabled / etc.) cannot
//     accidentally invalidate or clobber a working credential. Credential
//     operations are explicit and atomic.
//
//  3. The "is this configured?" metadata travels on the main resource
//     response (MCPServiceResponse.Credentials) — no separate GET endpoint
//     needed. Only PUT and DELETE live here.
type MCPCredentialsHandler struct {
	svc interfaces.MCPServiceService
}

// NewMCPCredentialsHandler constructs the handler.
func NewMCPCredentialsHandler(svc interfaces.MCPServiceService) *MCPCredentialsHandler {
	return &MCPCredentialsHandler{svc: svc}
}

// mcpCredentialsPutRequest is the body shape for PUT /credentials. The
// fields are pointers so the handler can distinguish "absent" (preserve)
// from "present and empty" (treat as no-op; clients should call DELETE to
// remove a credential). Non-empty values replace the stored secret.
type mcpCredentialsPutRequest struct {
	APIKey *string `json:"api_key,omitempty"`
	Token  *string `json:"token,omitempty"`
	// ClientSecret is the secret of a pre-registered OAuth client.
	ClientSecret *string `json:"client_secret,omitempty"`
}

// Put writes (creates or replaces) one or more credential fields on the MCP
// service. Triggers a connection recycle so the next upstream call uses the
// new credential.
//
// Put godoc
// @Summary      设置 MCP 服务凭据
// @Description  为指定字段写入新凭据；省略的字段保留原值；空字符串视为 no-op（如需删除请用 DELETE）
// @Tags         MCP服务
// @Accept       json
// @Produce      json
// @Param        id       path      string                  true  "MCP 服务 ID"
// @Param        request  body      map[string]interface{}  true  "{api_key?, token?, client_secret?: string}"
// @Success      200      {object}  handler.DataResponse{data=dto.CredentialsResponse}  "写入后的凭据状态"
// @Failure      400      {object}  errors.AppError         "请求参数错误"
// @Failure      403      {object}  errors.AppError         "无法修改内置MCP服务凭据"
// @Failure      404      {object}  errors.AppError         "服务不存在"
// @Failure      409      {object}  errors.AppError         "服务已被修改，请重新加载后再保存"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /mcp-services/{id}/credentials [put]
func (h *MCPCredentialsHandler) Put(c *gin.Context) {
	ctx := c.Request.Context()
	serviceID := c.Param("id")
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if tenantID == 0 {
		c.Error(errors.NewBadRequestError("Workspace ID cannot be empty"))
		return
	}

	var req mcpCredentialsPutRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}

	// The service checks ownership even when every field is omitted.
	updated, err := h.svc.UpdateMCPCredentials(ctx, tenantID, serviceID, req.APIKey, req.Token, req.ClientSecret)
	if err != nil {
		if stderrors.Is(err, types.ErrMCPServiceChanged) {
			_ = c.Error(errors.NewConflictError(types.ErrMCPServiceChanged.Error()))
			return
		}
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"service_id": secutils.SanitizeForLog(serviceID),
		})
		_ = c.Error(mcpCredentialAppError(err, "Failed to update MCP credentials"))
		return
	}

	resp := dto.CredentialsResponse{
		Fields: map[string]dto.CredentialFieldMetadata{
			"api_key":       {Configured: updated.AuthConfig != nil && updated.AuthConfig.APIKey != ""},
			"token":         {Configured: updated.AuthConfig != nil && updated.AuthConfig.Token != ""},
			"client_secret": {Configured: updated.AuthConfig != nil && updated.AuthConfig.ClientSecret != ""},
		},
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": resp})
}

// DeleteField removes one credential field. Recognized fields: "api_key",
// "token", "client_secret". Returns 204 on success (even if the field was
// already empty).
//
// DeleteField godoc
// @Summary      移除 MCP 服务的单个凭据字段
// @Description  删除指定字段的存储凭据；删除已为空的字段是幂等的
// @Tags         MCP服务
// @Produce      json
// @Param        id     path      string  true  "MCP 服务 ID"
// @Param        field  path      string  true  "字段名（api_key | token | client_secret）"
// @Success      204
// @Failure      400  {object}  errors.AppError  "字段名非法"
// @Failure      403  {object}  errors.AppError  "无法修改内置MCP服务凭据"
// @Failure      404  {object}  errors.AppError  "服务不存在"
// @Failure      409  {object}  errors.AppError  "服务已被修改，请重新加载后再保存"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /mcp-services/{id}/credentials/{field} [delete]
func (h *MCPCredentialsHandler) DeleteField(c *gin.Context) {
	ctx := c.Request.Context()
	serviceID := c.Param("id")
	field := c.Param("field")
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if tenantID == 0 {
		c.Error(errors.NewBadRequestError("Workspace ID cannot be empty"))
		return
	}
	if field != "api_key" && field != "token" && field != "client_secret" {
		c.Error(errors.NewBadRequestError("unknown credential field: " + secutils.SanitizeForLog(field)))
		return
	}

	if err := h.svc.ClearMCPCredential(ctx, tenantID, serviceID, field); err != nil {
		if stderrors.Is(err, types.ErrMCPServiceChanged) {
			_ = c.Error(errors.NewConflictError(types.ErrMCPServiceChanged.Error()))
			return
		}
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"service_id": secutils.SanitizeForLog(serviceID),
			"field":      field,
		})
		_ = c.Error(mcpCredentialAppError(err, "Failed to clear MCP credential"))
		return
	}
	c.Status(http.StatusNoContent)
}

func mcpCredentialAppError(err error, fallback string) *errors.AppError {
	switch {
	case stderrors.Is(err, types.ErrMCPServiceBuiltin):
		return errors.NewForbiddenError("builtin MCP services cannot have credentials modified")
	case stderrors.Is(err, types.ErrMCPServiceNotFound):
		return errors.NewNotFoundError("MCP service not found")
	default:
		return errors.NewInternalServerError(fallback)
	}
}
