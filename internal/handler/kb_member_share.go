package handler

import (
	"context"
	"errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

type KBMemberShareHandler struct {
	service interfaces.KBMemberShareService
}

func NewKBMemberShareHandler(service interfaces.KBMemberShareService) *KBMemberShareHandler {
	return &KBMemberShareHandler{service: service}
}

func (h *KBMemberShareHandler) List(c *gin.Context) {
	result, err := h.service.List(c.Request.Context(), c.Param("id"))
	writeKBMemberShare(c, http.StatusOK, result, err)
}

// ListOutgoing godoc
// @Summary 获取当前用户发出的知识库共享
// @Tags 知识库共享
// @Produce json
// @Success 200 {object} object{success=bool,data=[]types.OutgoingKnowledgeBaseShare}
// @Security Bearer
// @Router /outgoing-shared-knowledge-bases [get]
func (h *KBMemberShareHandler) ListOutgoing(c *gin.Context) {
	result, err := h.service.ListOutgoing(c.Request.Context())
	writeKBMemberShare(c, http.StatusOK, result, err)
}

func (h *KBMemberShareHandler) Issue(c *gin.Context) {
	var request types.KBMemberInviteRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("invalid knowledge base member request"))
		return
	}
	result, err := h.service.Issue(c.Request.Context(), c.Param("id"), request)
	writeKBMemberShare(c, http.StatusCreated, result, err)
}

func (h *KBMemberShareHandler) UpdateDefaultPermission(c *gin.Context) {
	var request struct {
		Permission types.OrgMemberRole `json:"default_permission" binding:"required"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("default_permission is required"))
		return
	}
	err := h.service.UpdateDefaultPermission(c.Request.Context(), c.Param("id"), request.Permission)
	writeKBMemberShare(c, http.StatusOK, gin.H{"default_permission": request.Permission}, err)
}

func (h *KBMemberShareHandler) UpdatePermission(c *gin.Context) {
	var request struct {
		Permission types.OrgMemberRole `json:"permission" binding:"required"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("permission is required"))
		return
	}
	member, err := h.service.UpdatePermission(c.Request.Context(), c.Param("id"), c.Param("member_id"), request.Permission)
	writeKBMemberShare(c, http.StatusOK, member, err)
}

// Revoke handles both the single-member route and the whole-library route.
func (h *KBMemberShareHandler) Revoke(c *gin.Context) {
	count, err := h.service.Revoke(c.Request.Context(), c.Param("id"), c.Param("member_id"))
	writeKBMemberShare(c, http.StatusOK, gin.H{"revoked_count": count}, err)
}

func (h *KBMemberShareHandler) Enabled(c *gin.Context) {
	_, err := service.SignedInKBMember(c.Request.Context())
	writeKBMemberShare(c, http.StatusOK, gin.H{"enabled": true}, err)
}

func (h *KBMemberShareHandler) Preview(c *gin.Context) {
	h.invitation(c, h.service.Preview)
}

func (h *KBMemberShareHandler) Accept(c *gin.Context) {
	h.invitation(c, h.service.Accept)
}

func (h *KBMemberShareHandler) invitation(c *gin.Context, open func(context.Context, string) (*types.KBMemberInvitationView, error)) {
	var request struct {
		Token string `json:"token" binding:"required"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		_ = c.Error(apperrors.NewBadRequestError("token is required"))
		return
	}
	result, err := open(c.Request.Context(), request.Token)
	writeKBMemberShare(c, http.StatusOK, result, err)
}

func writeKBMemberShare(c *gin.Context, status int, data any, err error) {
	switch {
	case err == nil:
		c.JSON(status, gin.H{"success": true, "data": data})
	case errors.Is(err, service.ErrKBMemberLoginRequired):
		_ = c.Error(apperrors.NewUnauthorizedError("a signed-in WeKnora user is required"))
	case errors.Is(err, service.ErrKBMemberInvalidInput):
		_ = c.Error(apperrors.NewBadRequestError("invalid recipient or permission"))
	case errors.Is(err, repository.ErrKBMemberInvalidRecipient):
		_ = c.Error(apperrors.NewBadRequestError("recipient must be an active user other than the creator"))
	case errors.Is(err, repository.ErrKBMemberShareNotFound), errors.Is(err, service.ErrKBMemberInvalidToken):
		_ = c.Error(apperrors.NewNotFoundError("knowledge base, member, or invitation not found"))
	case errors.Is(err, repository.ErrKBMemberActiveOrgShare):
		_ = c.Error(apperrors.NewConflictError("remove the library's active organization shares before using member invitations").
			WithDetails(gin.H{"reason": "active_organization_share"}))
	case errors.Is(err, repository.ErrKBMemberUnboundFile):
		_ = c.Error(apperrors.NewConflictError("the library contains files without verified ownership; repair or re-import them before inviting members").
			WithDetails(gin.H{"reason": "unbound_legacy_file"}))
	case errors.Is(err, repository.ErrKBMemberAlreadyAccepted):
		_ = c.Error(apperrors.NewConflictError("user already has an accepted share"))
	default:
		logger.ErrorWithFields(c.Request.Context(), err, nil)
		_ = c.Error(apperrors.NewInternalServerError("could not process knowledge base share"))
	}
}
