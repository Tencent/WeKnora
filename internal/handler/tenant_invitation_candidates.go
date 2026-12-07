package handler

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// maxInvitationBatchSize bounds one batch invitation request.
const maxInvitationBatchSize = 100

const autoAcceptInvitationSettingKey = "tenant.auto_accept_invitation"
const autoAcceptInvitationSettingEnv = "WEKNORA_TENANT_AUTO_ACCEPT_INVITATION"

// autoAcceptEnabled reads tenant.auto_accept_invitation with its existing
// semantics (default false). It never writes the setting.
func (h *TenantInvitationHandler) autoAcceptEnabled(ctx context.Context) bool {
	return h.systemSettingSvc != nil &&
		h.systemSettingSvc.GetBool(ctx, autoAcceptInvitationSettingKey, autoAcceptInvitationSettingEnv, false)
}

// inviterFromContext attributes an invite to a human caller only (synthetic
// API-key users are never recorded as invited_by).
func inviterFromContext(ctx context.Context) *string {
	caller, _ := types.UserIDFromContext(ctx)
	if caller != "" && !types.IsSyntheticUserID(caller) {
		return &caller
	}
	return nil
}

// resolveInvitee turns the request identifier into an invitable user. The
// legacy email path keeps its original semantics (no status check); the new
// user_id path re-validates server-side that the account exists and is active.
// On failure it records the error on the gin context and returns ok=false.
func (h *TenantInvitationHandler) resolveInvitee(
	c *gin.Context, ctx context.Context, req createInvitationRequest,
) (*types.User, bool) {
	email := strings.TrimSpace(req.Email)
	userID := strings.TrimSpace(req.UserID)
	switch {
	case email == "" && userID == "":
		c.Error(apperrors.NewValidationError("email or user_id is required"))
		return nil, false
	case email != "" && userID != "":
		c.Error(apperrors.NewValidationError("provide either email or user_id, not both"))
		return nil, false
	case userID != "":
		user, err := h.userService.GetUserByID(ctx, userID)
		if err != nil && !errors.Is(err, apprepo.ErrUserNotFound) {
			logger.Errorf(ctx, "GetUserByID failed: user=%s err=%v", secutils.SanitizeForLog(userID), err)
			c.Error(apperrors.NewInternalServerError("failed to look up user").WithDetails(err.Error()))
			return nil, false
		}
		if err != nil || user == nil {
			c.Error(apperrors.NewNotFoundError("user not found"))
			return nil, false
		}
		if !user.IsActive {
			c.Error(apperrors.NewValidationError("user account is not available for invitation"))
			return nil, false
		}
		return user, true
	}

	user, err := h.userService.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, apprepo.ErrUserNotFound) {
			c.Error(apperrors.NewNotFoundError(
				"user with this email is not registered; ask them to sign up first"))
			return nil, false
		}
		logger.Errorf(ctx, "GetUserByEmail failed: email=%s err=%v",
			secutils.SanitizeForLog(req.Email), err)
		c.Error(apperrors.NewInternalServerError("failed to look up user").WithDetails(err.Error()))
		return nil, false
	}
	return user, true
}

// ListInvitationCandidates godoc
// @Summary      列出可邀请的已注册用户
// @Description  Owner 在人员选择器中分页浏览/搜索已注册且启用的账号（姓名、OA 账号、工号、邮箱，大小写不敏感）。默认排除当前空间已有成员；待接受邀请的账号带 status=pending 且不可再次邀请。仅 JWT 会话可访问，API Key / 个人 MCP Key 一律拒绝。
// @Tags         空间邀请
// @Produce      json
// @Param        id         path   string  true   "空间 ID"
// @Param        q          query  string  false  "搜索关键词（可为空，最长 128 字符）"
// @Param        page       query  int     false  "页码（从 1 起）"  default(1)
// @Param        page_size  query  int     false  "每页数量（最大 50）"  default(20)
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /tenants/{id}/invitation-candidates [get]
func (h *TenantInvitationHandler) ListInvitationCandidates(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID, ok := parseTenantIDFromPath(c)
	if !ok {
		return
	}
	if h.candidateService == nil {
		c.Error(apperrors.NewInternalServerError("invitation candidate directory unavailable"))
		return
	}
	page, pageSize, ok := parseListPagination(c)
	if !ok {
		return
	}
	if pageSize > service.InvitationCandidateMaxPageSize {
		pageSize = service.InvitationCandidateMaxPageSize
	}
	q := strings.TrimSpace(c.Query("q"))

	candidates, total, err := h.candidateService.List(ctx, tenantID, q, page, pageSize)
	if err != nil {
		if errors.Is(err, service.ErrInvitationCandidateKeywordTooLong) {
			c.Error(apperrors.NewValidationError("q must be at most 128 characters"))
			return
		}
		logger.Errorf(ctx, "ListInvitationCandidates failed: tenant=%d err=%v", tenantID, err)
		c.Error(apperrors.NewInternalServerError("failed to list invitation candidates").WithDetails(err.Error()))
		return
	}
	// The directory exposes personal data: never cache it in shared proxies.
	c.Header("Cache-Control", "no-store, private")
	c.Header("Pragma", "no-cache")
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"candidates": candidates,
			"total":      total,
			"page":       page,
			"page_size":  pageSize,
		},
	})
}

// createInvitationsBatchRequest is the body for POST /tenants/:id/invitations/batch.
type createInvitationsBatchRequest struct {
	UserIDs []string         `json:"user_ids" binding:"required"`
	Role    types.TenantRole `json:"role" binding:"required"`
	Message string           `json:"message"`
}

// normalizeBatchUserIDs trims, drops empties and de-duplicates (first wins).
func normalizeBatchUserIDs(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// CreateInvitationsBatch godoc
// @Summary      批量邀请已注册用户
// @Description  Owner 用同一角色批量邀请多个已注册用户（user_ids）。逐人返回 invited/added/already_member/already_invited/not_found/ineligible/failed；整体始终 200，失败项可只重提失败人员重试（重复提交不会产生重复邀请）。开启 tenant.auto_accept_invitation 时逐人直接加入（status=added）。
// @Tags         空间邀请
// @Accept       json
// @Produce      json
// @Param        id       path  string                         true  "空间 ID"
// @Param        request  body  createInvitationsBatchRequest  true  "批量邀请请求"
// @Success      200  {object}  map[string]interface{}
// @Security     Bearer
// @Router       /tenants/{id}/invitations/batch [post]
func (h *TenantInvitationHandler) CreateInvitationsBatch(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID, ok := parseTenantIDFromPath(c)
	if !ok {
		return
	}
	var req createInvitationsBatchRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(apperrors.NewValidationError("invalid request body").WithDetails(err.Error()))
		return
	}
	if !req.Role.IsValid() {
		c.Error(apperrors.NewValidationError("role must be one of owner/admin/contributor/viewer"))
		return
	}
	ids := normalizeBatchUserIDs(req.UserIDs)
	if len(ids) == 0 {
		c.Error(apperrors.NewValidationError("user_ids must contain at least one user id"))
		return
	}
	if len(ids) > maxInvitationBatchSize {
		c.Error(apperrors.NewValidationError("too many users in one batch; maximum is 100"))
		return
	}

	autoAccept := h.autoAcceptEnabled(ctx)
	if autoAccept && h.memberService == nil {
		logger.Errorf(ctx, "auto_accept_invitation enabled but memberService is nil; tenant=%d", tenantID)
		c.Error(apperrors.NewInternalServerError("failed to add member"))
		return
	}
	invitedBy := inviterFromContext(ctx)

	results := make([]types.InvitationBatchResult, 0, len(ids))
	for _, id := range ids {
		if ctx.Err() != nil {
			results = append(results, types.InvitationBatchResult{
				UserID: id, Status: types.InvitationBatchStatusFailed,
				Retryable: true, Message: "request cancelled before this user was processed",
			})
			continue
		}
		results = append(results, h.inviteOneUser(ctx, tenantID, id, req.Role, invitedBy, req.Message, autoAccept))
	}
	summary := types.SummarizeInvitationBatch(results)
	logger.Infof(ctx, "batch invitation: tenant=%d total=%d ok=%d dup=%d failed=%d auto_accept=%t",
		tenantID, summary.Total, summary.Succeeded, summary.Duplicate, summary.Failed, autoAccept)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"results":     results,
			"summary":     summary,
			"auto_accept": autoAccept,
		},
	})
}

// inviteOneUser processes one batch member through the SAME services as the
// single invite path (invitation Create / member AddMember, which emit the
// audit log), after re-validating the account server-side.
func (h *TenantInvitationHandler) inviteOneUser(
	ctx context.Context,
	tenantID uint64,
	userID string,
	role types.TenantRole,
	invitedBy *string,
	message string,
	autoAccept bool,
) types.InvitationBatchResult {
	res := types.InvitationBatchResult{UserID: userID}

	user, err := h.userService.GetUserByID(ctx, userID)
	if err != nil && !errors.Is(err, apprepo.ErrUserNotFound) {
		logger.Errorf(ctx, "batch invite: GetUserByID failed: user=%s err=%v", secutils.SanitizeForLog(userID), err)
		res.Status, res.Retryable, res.Message = types.InvitationBatchStatusFailed, true, "failed to look up user"
		return res
	}
	if err != nil || user == nil {
		res.Status, res.Message = types.InvitationBatchStatusNotFound, "user not found"
		return res
	}
	if !user.IsActive {
		res.Status, res.Message = types.InvitationBatchStatusIneligible, "user account is not available for invitation"
		return res
	}

	if autoAccept {
		_, joinErr := h.joinAutoAccepted(ctx, user, tenantID, role, invitedBy)
		switch {
		case joinErr == nil:
			res.Status = types.InvitationBatchStatusAdded
		case errors.Is(joinErr, errDefaultTenantUpdate):
			// The membership exists; only the home-workspace default failed.
			// Reporting success keeps retries from producing a duplicate.
			logger.Errorf(ctx, "batch auto_accept: member added but default tenant update failed: user=%s tenant=%d err=%v",
				user.ID, tenantID, joinErr)
			res.Status = types.InvitationBatchStatusAdded
			res.Message = "added; default workspace update failed"
		case errors.Is(joinErr, service.ErrMembershipAlreadyExists):
			res.Status, res.Message = types.InvitationBatchStatusAlreadyMember, joinErr.Error()
		case errors.Is(joinErr, service.ErrAPIKeyCannotAssignOwner), errors.Is(joinErr, service.ErrInvalidTenantRole):
			res.Status, res.Message = types.InvitationBatchStatusFailed, joinErr.Error()
		default:
			logger.Errorf(ctx, "batch auto_accept failed: user=%s tenant=%d err=%v", user.ID, tenantID, joinErr)
			res.Status, res.Retryable, res.Message = types.InvitationBatchStatusFailed, true, "failed to add member"
		}
		return res
	}

	inv, createErr := h.invitationService.Create(ctx, tenantID, user.ID, role, invitedBy, message)
	switch {
	case createErr == nil:
		res.Status = types.InvitationBatchStatusInvited
		res.InvitationID = inv.ID
	case errors.Is(createErr, service.ErrAlreadyMember):
		res.Status, res.Message = types.InvitationBatchStatusAlreadyMember, createErr.Error()
	case errors.Is(createErr, service.ErrPendingInvitationExists):
		res.Status, res.Message = types.InvitationBatchStatusAlreadyInvited, createErr.Error()
	case errors.Is(createErr, service.ErrAPIKeyCannotAssignOwner), errors.Is(createErr, service.ErrInvalidTenantRole):
		res.Status, res.Message = types.InvitationBatchStatusFailed, createErr.Error()
	default:
		logger.Errorf(ctx, "batch invite failed: user=%s tenant=%d err=%v", user.ID, tenantID, createErr)
		res.Status, res.Retryable, res.Message = types.InvitationBatchStatusFailed, true, "failed to create invitation"
	}
	return res
}
