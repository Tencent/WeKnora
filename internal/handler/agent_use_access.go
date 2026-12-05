package handler

import (
	"errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// GetAgentUseAccess exposes usage principals only through the administrator route.
// @Summary 获取智能体使用名单
// @Tags 智能体
// @Produce json
// @Param id path string true "内置或自定义智能体 ID"
// @Success 200 {object} handler.DataResponse{data=types.AgentUseAccess}
// @Failure 403 {object} apperrors.AppError
// @Failure 404 {object} apperrors.AppError
// @Security Bearer
// @Security ApiKeyAuth
// @Router /agents/{id}/use-access [get]
func (h *CustomAgentHandler) GetAgentUseAccess(c *gin.Context) {
	ctx := c.Request.Context()
	scope, machine := types.TenantAPIKeyScopeFromContext(ctx)
	admin := types.TenantRoleIsTrusted(ctx) && types.CallerFromContext(ctx).Role.HasPermission(types.TenantRoleAdmin)
	if (machine && !scope.FullAccess) ||
		(!machine && !admin) {
		_ = c.Error(apperrors.NewForbiddenError("workspace administrator required"))
		return
	}
	agent, err := h.service.GetAgentByID(c.Request.Context(), c.Param("id"))
	if errors.Is(err, service.ErrAgentNotFound) {
		_ = c.Error(apperrors.NewNotFoundError("agent not found"))
		return
	}
	if err != nil {
		_ = c.Error(apperrors.NewInternalServerError("failed to load agent policy"))
		return
	}
	policy := agent.UseAccess
	if policy == nil {
		policy = &types.AgentUseAccess{Mode: "workspace"}
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": policy})
}

// SetAgentUseAccess replaces the allowlist for one built-in or custom agent.
// @Summary 设置智能体使用名单
// @Description 仅本空间 Admin/Owner 或 full-access API key 可管理，不改变智能体编辑或工具执行权限。
// @Tags 智能体
// @Accept json
// @Produce json
// @Param id path string true "内置或自定义智能体 ID"
// @Param request body types.AgentUseAccess true "使用策略"
// @Success 200 {object} handler.DataResponse{data=types.AgentUseAccess}
// @Failure 400 {object} apperrors.AppError
// @Failure 403 {object} apperrors.AppError
// @Failure 404 {object} apperrors.AppError
// @Security Bearer
// @Security ApiKeyAuth
// @Router /agents/{id}/use-access [put]
func (h *CustomAgentHandler) SetAgentUseAccess(c *gin.Context) {
	var policy types.AgentUseAccess
	if err := c.ShouldBindJSON(&policy); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid usage policy"))
		return
	}
	if err := h.service.SetAgentUseAccess(c.Request.Context(), c.Param("id"), &policy); err != nil {
		if errors.Is(err, service.ErrAgentNotFound) {
			_ = c.Error(apperrors.NewNotFoundError("agent not found"))
		} else {
			_ = c.Error(err)
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": policy})
}
