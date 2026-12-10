package handler

import (
	"errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// GetKnowledgeBaseReadAccess exposes policy principals only to administrators.
// @Summary 获取知识库的空间内读取策略
// @Tags 知识库
// @Produce json
// @Param id path string true "知识库 ID"
// @Success 200 {object} handler.DataResponse{data=types.KBReadAccess}
// @Failure 403 {object} apperrors.AppError
// @Failure 404 {object} apperrors.AppError
// @Security Bearer
// @Security ApiKeyAuth
// @Router /knowledge-bases/{id}/read-access [get]
func (h *KnowledgeBaseHandler) GetKnowledgeBaseReadAccess(c *gin.Context) {
	ctx := c.Request.Context()
	scope, machine := types.TenantAPIKeyScopeFromContext(ctx)
	admin := types.TenantRoleIsTrusted(ctx) && types.CallerFromContext(ctx).Role.HasPermission(types.TenantRoleAdmin)
	if (machine && !scope.FullAccess) ||
		(!machine && !admin) {
		_ = c.Error(apperrors.NewForbiddenError("workspace administrator required"))
		return
	}
	kb, err := h.service.GetKnowledgeBaseByID(c.Request.Context(), c.Param("id"))
	if err != nil && !errors.Is(err, repository.ErrKnowledgeBaseNotFound) {
		_ = c.Error(apperrors.NewInternalServerError("failed to load knowledge base policy"))
		return
	}
	if err != nil || kb == nil || kb.TenantID != types.CallerFromContext(c.Request.Context()).TenantID {
		_ = c.Error(apperrors.NewNotFoundError("knowledge base not found"))
		return
	}
	policy := kb.ReadAccess
	if policy == nil {
		policy = &types.KBReadAccess{Mode: "workspace"}
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": policy})
}

// SetKnowledgeBaseReadAccess replaces the optional direct-read policy.
// @Summary 设置知识库的空间内读取策略
// @Description 仅本空间 Admin/Owner 或 full-access API key 可管理读取名单，不授予编辑权限。
// @Tags 知识库
// @Accept json
// @Produce json
// @Param id path string true "知识库 ID"
// @Param request body types.KBReadAccess true "读取策略"
// @Success 200 {object} handler.DataResponse{data=types.KBReadAccess}
// @Failure 400 {object} apperrors.AppError
// @Failure 403 {object} apperrors.AppError
// @Failure 404 {object} apperrors.AppError
// @Security Bearer
// @Security ApiKeyAuth
// @Router /knowledge-bases/{id}/read-access [put]
func (h *KnowledgeBaseHandler) SetKnowledgeBaseReadAccess(c *gin.Context) {
	var policy types.KBReadAccess
	if err := c.ShouldBindJSON(&policy); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid read access policy"))
		return
	}
	if err := h.service.SetKnowledgeBaseReadAccess(c.Request.Context(), c.Param("id"), &policy); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": policy})
}
