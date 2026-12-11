package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// KBMemberHandler exposes the KB ACL member/visibility API (design §9):
//
//	GET    /knowledge-bases/:id/members
//	POST   /knowledge-bases/:id/members
//	PUT    /knowledge-bases/:id/members/:user_id
//	DELETE /knowledge-bases/:id/members/:user_id
//	PUT    /knowledge-bases/:id/visibility
//
// The route layer enforces the JWT floor (Viewer/Contributor) and KB read
// access; the service layer enforces the member-management matrix (R1-R8) and
// the D10 sharing-surface probe. This handler only binds/validates input,
// maps service errors to the §9.3 contract and renders the §9.2/§9.4 shapes.
type KBMemberHandler struct {
	members interfaces.KBMemberService
}

// NewKBMemberHandler wires the KB member service.
func NewKBMemberHandler(members interfaces.KBMemberService) *KBMemberHandler {
	return &KBMemberHandler{members: members}
}

// Error details reasons (§9.3). The `reason` key is stable API surface: the
// frontend switches on it instead of parsing messages.
const (
	kbMemberReasonMemberNotFound = "member_not_found"
	kbMemberReasonMemberExists   = "member_exists"
	kbMemberReasonCreatorProtect = "creator_protected"
	kbMemberReasonNoAuthority    = "no_manage_authority"
	kbMemberReasonInvalidRole    = "invalid_role"
	kbMemberReasonInvalidVis     = "invalid_visibility"
	kbMemberReasonTenantCap      = "role_exceeds_tenant_cap"
	kbMemberReasonGrantorCap     = "role_exceeds_grantor"
	kbMemberReasonNotInWorkspace = "user_not_in_workspace"
	kbMemberReasonKBNotFound     = "kb_not_found"
)

// ListMembers godoc
// @Summary      列出知识库成员
// @Description  分页返回知识库的创建者与显式成员（design §9.2）。creator 固定为第 1 页首行且计入 page_size；
// @Description  非管理员调用者（caller.can_manage_members=false）的响应省略 tenant_role。
// @Tags         知识库成员
// @Produce      json
// @Param        id         path   string  true   "知识库 ID"
// @Param        q          query  string  false  "按邮箱/用户名模糊筛选"
// @Param        page       query  int     false  "页码（从 1 起）"  default(1)
// @Param        page_size  query  int     false  "每页数量（最大 100）"  default(20)
// @Success      200  {object}  types.KBMemberPage  "成员分页"
// @Failure      403  {object}  apperrors.AppError     "无成员管理权限"
// @Failure      404  {object}  apperrors.AppError     "知识库不存在"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/members [get]
func (h *KBMemberHandler) ListMembers(c *gin.Context) {
	ctx := c.Request.Context()
	kbID, ok := kbMemberPathID(c)
	if !ok {
		return
	}
	page, pageSize := kbMemberPagination(c)
	result, err := h.members.ListMembers(ctx, kbID, types.KBMemberListQuery{
		Page:     page,
		PageSize: pageSize,
		Search:   strings.TrimSpace(c.Query("q")),
	})
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

// AddMember godoc
// @Summary      添加知识库成员
// @Description  向知识库授予一个存储 KB 角色（viewer/editor/admin）。
// @Description  被授予人的租户角色会裁剪其 KB 角色上限（design R1-R8）。重复添加返回 409 member_exists。
// @Description  调用者必须是租户 Owner/Admin、KB creator（租户 Contributor+）或 members 态 KB 的 admin 成员（租户 Contributor+）；
// @Tags         知识库成员
// @Accept       json
// @Produce      json
// @Param        id       path  string                     true  "知识库 ID"
// @Param        request  body  types.AddKBMemberRequest    true  "成员与角色"
// @Success      201  {object}  map[string]interface{}      "创建的成员"
// @Failure      400  {object}  apperrors.AppError             "角色非法或超出上限"
// @Failure      403  {object}  apperrors.AppError             "no_manage_authority"
// @Failure      404  {object}  apperrors.AppError             "知识库/用户不存在"
// @Failure      409  {object}  apperrors.AppError             "member_exists / creator_protected"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/members [post]
func (h *KBMemberHandler) AddMember(c *gin.Context) {
	ctx := c.Request.Context()
	kbID, ok := kbMemberPathID(c)
	if !ok {
		return
	}
	var req types.AddKBMemberRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewValidationError("invalid request body").WithDetails(map[string]any{
			"reason": kbMemberReasonInvalidRole,
			"error":  err.Error(),
		}))
		return
	}
	if !req.Role.IsValid() {
		_ = c.Error(apperrors.NewValidationError("role must be one of viewer/editor/admin").WithDetails(
			map[string]any{"reason": kbMemberReasonInvalidRole},
		))
		return
	}
	view, err := h.members.AddMember(ctx, kbID, &req)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": view})
}

// UpdateMemberRole godoc
// @Summary      修改知识库成员角色
// @Description  修改显式成员的存储 KB 角色。同角色 PUT 幂等返回 200 且不产生审计；creator 不可修改（409 creator_protected）；
// @Description  不存在的成员返回 404 member_not_found。
// @Tags         知识库成员
// @Accept       json
// @Produce      json
// @Param        id       path  string                            true  "知识库 ID"
// @Param        user_id  path  string                            true  "成员用户 ID"
// @Param        request  body  types.UpdateKBMemberRoleRequest    true  "新角色"
// @Success      200  {object}  map[string]interface{}             "更新后的成员"
// @Failure      400  {object}  apperrors.AppError                    "角色非法或超出上限"
// @Failure      403  {object}  apperrors.AppError                    "no_manage_authority"
// @Failure      404  {object}  apperrors.AppError                    "member_not_found / 知识库不存在"
// @Failure      409  {object}  apperrors.AppError                    "creator_protected"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/members/{user_id} [put]
func (h *KBMemberHandler) UpdateMemberRole(c *gin.Context) {
	ctx := c.Request.Context()
	kbID, ok := kbMemberPathID(c)
	if !ok {
		return
	}
	userID, ok := kbMemberPathUserID(c)
	if !ok {
		return
	}
	var req types.UpdateKBMemberRoleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewValidationError("invalid request body").WithDetails(map[string]any{
			"reason": kbMemberReasonInvalidRole,
			"error":  err.Error(),
		}))
		return
	}
	if !req.Role.IsValid() {
		_ = c.Error(apperrors.NewValidationError("role must be one of viewer/editor/admin").WithDetails(
			map[string]any{"reason": kbMemberReasonInvalidRole},
		))
		return
	}
	view, err := h.members.UpdateMemberRole(ctx, kbID, userID, &req)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": view})
}

// RemoveMember godoc
// @Summary      移除知识库成员
// @Description  撤销一个显式成员关系（软删除，保留历史行）。creator 不可移除（409 creator_protected）；不存在的成员返回 404 member_not_found。
// @Tags         知识库成员
// @Produce      json
// @Param        id       path  string  true  "知识库 ID"
// @Param        user_id  path  string  true  "成员用户 ID"
// @Success      200  {object}  map[string]interface{}  "移除结果"
// @Failure      403  {object}  apperrors.AppError         "no_manage_authority"
// @Failure      404  {object}  apperrors.AppError         "member_not_found / 知识库不存在"
// @Failure      409  {object}  apperrors.AppError         "creator_protected"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/members/{user_id} [delete]
func (h *KBMemberHandler) RemoveMember(c *gin.Context) {
	ctx := c.Request.Context()
	kbID, ok := kbMemberPathID(c)
	if !ok {
		return
	}
	userID, ok := kbMemberPathUserID(c)
	if !ok {
		return
	}
	if err := h.members.RemoveMember(ctx, kbID, userID); err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"removed": true, "user_id": userID}})
}

// UpdateVisibility godoc
// @Summary      切换知识库可见性
// @Description  切换 visibility（tenant/members）。仅 creator 或租户 Owner/Admin 可操作；
// @Description  members→tenant 直接允许。同值幂等。
// @Description  tenant→members 前会探测共享面（组织分享 / shared agent selected / embed / IM / automation），
// @Description  仍有引用时返回 409 并在 details.reason 给出冲突类别；
// @Tags         知识库成员
// @Accept       json
// @Produce      json
// @Param        id       path  string  true  "知识库 ID"
// @Param        request  body  types.UpdateKBVisibilityRequest  true  "目标可见性"
// @Success      200  {object}  map[string]interface{}  "更新后的知识库与 warnings"
// @Failure      400  {object}  apperrors.AppError         "invalid_visibility"
// @Failure      403  {object}  apperrors.AppError         "no_manage_authority"
// @Failure      404  {object}  apperrors.AppError         "知识库不存在"
// @Failure      409  {object}  apperrors.AppError         "kb_shared_to_org / shared_agent_conflict / embed_channel_conflict / im_channel_conflict / automation_conflict"
// @Failure      503  {object}  apperrors.AppError         "共享面探测失败（fail closed）"
// @Security     Bearer
// @Router       /knowledge-bases/{id}/visibility [put]
func (h *KBMemberHandler) UpdateVisibility(c *gin.Context) {
	ctx := c.Request.Context()
	kbID, ok := kbMemberPathID(c)
	if !ok {
		return
	}
	var req types.UpdateKBVisibilityRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		_ = c.Error(apperrors.NewValidationError("invalid request body").WithDetails(map[string]any{
			"reason": kbMemberReasonInvalidVis,
			"error":  err.Error(),
		}))
		return
	}
	if !req.Visibility.IsValid() {
		_ = c.Error(apperrors.NewValidationError("visibility must be one of tenant/members").WithDetails(
			map[string]any{"reason": kbMemberReasonInvalidVis},
		))
		return
	}
	kb, warnings, err := h.members.SetVisibility(ctx, kbID, req.Visibility)
	if err != nil {
		h.fail(c, err)
		return
	}
	resp := gin.H{"success": true, "data": kb}
	if len(warnings) > 0 {
		resp["warnings"] = warnings
	}
	c.JSON(http.StatusOK, resp)
}

// fail maps a service/repository error to the §9.3 API error contract.
func (h *KBMemberHandler) fail(c *gin.Context, err error) {
	_ = c.Error(kbMemberAPIError(err))
}

// kbMemberAPIError maps the service sentinels to the documented HTTP codes and
// error details reasons (design §9.3). Anything unmapped is a 500: the handler
// never guesses an authorization meaning for an unknown failure.
func kbMemberAPIError(err error) error {
	var conflict *service.KBVisibilityConflictError
	switch {
	case errors.As(err, &conflict):
		return apperrors.NewConflictError("knowledge base is still used by a sharing surface").
			WithDetails(conflict.Details())
	case errors.Is(err, service.ErrKBVisibilityProbeFailed):
		return apperrors.NewServiceUnavailableError("cannot verify sharing-surface references right now")
	case errors.Is(err, repository.ErrKBMemberNotFound):
		return apperrors.NewNotFoundError("member not found").
			WithDetails(map[string]any{"reason": kbMemberReasonMemberNotFound})
	case errors.Is(err, service.ErrKBMemberNotInWorkspace):
		return apperrors.NewNotFoundError("user is not an active member of this workspace").
			WithDetails(map[string]any{"reason": kbMemberReasonNotInWorkspace})
	case errors.Is(err, repository.ErrKnowledgeBaseNotFound):
		return apperrors.NewNotFoundError("knowledge base not found").
			WithDetails(map[string]any{"reason": kbMemberReasonKBNotFound})
	case errors.Is(err, repository.ErrKBMemberExists):
		return apperrors.NewConflictError("user is already a member of this knowledge base").
			WithDetails(map[string]any{"reason": kbMemberReasonMemberExists})
	case errors.Is(err, service.ErrKBMemberCreatorProtected):
		return apperrors.NewConflictError("the knowledge base creator cannot be changed").
			WithDetails(map[string]any{"reason": kbMemberReasonCreatorProtect})
	case errors.Is(err, service.ErrKBMemberNoAuthority):
		return apperrors.NewForbiddenError("you cannot manage members of this knowledge base").
			WithDetails(map[string]any{"reason": kbMemberReasonNoAuthority})
	case errors.Is(err, service.ErrKBMemberInvalidRole):
		return apperrors.NewValidationError("role must be one of viewer/editor/admin").
			WithDetails(map[string]any{"reason": kbMemberReasonInvalidRole})
	case errors.Is(err, service.ErrKBMemberInvalidVisibility):
		return apperrors.NewValidationError("visibility must be one of tenant/members").
			WithDetails(map[string]any{"reason": kbMemberReasonInvalidVis})
	case errors.Is(err, service.ErrKBMemberRoleExceedsTenantCap):
		return apperrors.NewValidationError("role exceeds the subject's workspace-role cap").
			WithDetails(map[string]any{"reason": kbMemberReasonTenantCap})
	case errors.Is(err, service.ErrKBMemberRoleExceedsGrantor):
		return apperrors.NewValidationError("role exceeds what you may grant").
			WithDetails(map[string]any{"reason": kbMemberReasonGrantorCap})
	default:
		return apperrors.NewInternalServerError("failed to process knowledge base member request").
			WithDetails(err.Error())
	}
}

// kbMemberPathID reads the KB id from the :id route parameter.
func kbMemberPathID(c *gin.Context) (string, bool) {
	kbID := strings.TrimSpace(c.Param("id"))
	if kbID == "" {
		_ = c.Error(apperrors.NewNotFoundError("knowledge base not found").
			WithDetails(map[string]any{"reason": kbMemberReasonKBNotFound}))
		return "", false
	}
	return kbID, true
}

// kbMemberPathUserID reads the subject user id from the :user_id route
// parameter. An empty value is a 404 member_not_found: there is no member row
// for an empty principal.
func kbMemberPathUserID(c *gin.Context) (string, bool) {
	userID := strings.TrimSpace(c.Param("user_id"))
	if userID == "" {
		_ = c.Error(apperrors.NewNotFoundError("member not found").
			WithDetails(map[string]any{"reason": kbMemberReasonMemberNotFound}))
		return "", false
	}
	return userID, true
}

// kbMemberPagination parses ?page/?page_size tolerantly: the design (§9.2)
// says invalid values are corrected to the defaults, not rejected. The service
// performs the actual clamping.
func kbMemberPagination(c *gin.Context) (page, pageSize int) {
	if raw := strings.TrimSpace(c.Query("page")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			page = parsed
		} else {
			logger.Warnf(c.Request.Context(), "kb member list: invalid page %q ignored", raw)
		}
	}
	if raw := strings.TrimSpace(c.Query("page_size")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			pageSize = parsed
		} else {
			logger.Warnf(c.Request.Context(), "kb member list: invalid page_size %q ignored", raw)
		}
	}
	return page, pageSize
}
