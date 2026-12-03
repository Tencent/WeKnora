package handler

import (
	"errors"
	"net/http"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type RenameSystemUserRequest struct {
	Username string `json:"username" binding:"required"`
}

// RenameUser godoc
// @Summary Rename a platform user (SystemAdmin)
// @Description Updates only the username (2–50 characters after trimming whitespace).
// @Tags System Admin
// @Accept json
// @Produce json
// @Security Bearer
// @Param user_id path string true "User ID"
// @Param request body RenameSystemUserRequest true "New username"
// @Success 200 {object} types.UserInfo
// @Failure 400 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Router /system/admin/users/{user_id}/username [patch]
func (h *SystemHandler) RenameUser(c *gin.Context) {
	var req RenameSystemUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid username request"})
		return
	}
	ctx := c.Request.Context()
	user, err := h.userSvc.RenameUser(ctx, c.Param("user_id"), req.Username)
	if err != nil {
		writeUserIdentityError(c, err)
		return
	}
	h.emitAdminAudit(ctx, types.AuditActionSystemUserRenamed, user, map[string]any{"target_username": user.Username})
	c.JSON(http.StatusOK, user.ToUserInfo())
}

// SoftDeleteUser godoc
// @Summary Soft-delete a platform user (SystemAdmin)
// @Description Revokes login sessions and marks the user deleted without removing their database row. Self-deletion and deleting the last active system administrator are rejected.
// @Tags System Admin
// @Security Bearer
// @Param user_id path string true "User ID"
// @Success 204
// @Failure 400 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 404 {object} map[string]interface{}
// @Router /system/admin/users/{user_id} [delete]
func (h *SystemHandler) SoftDeleteUser(c *gin.Context) {
	ctx := c.Request.Context()
	actorID, ok := types.UserIDFromContext(ctx)
	if !ok || actorID == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "System administrator required"})
		return
	}
	user, err := h.userSvc.SoftDeleteUser(ctx, c.Param("user_id"), actorID)
	if err != nil {
		writeUserIdentityError(c, err)
		return
	}
	h.emitAdminAudit(ctx, types.AuditActionSystemUserDeleted, user, map[string]any{"target_username": user.Username, "sessions_revoked": true})
	c.Status(http.StatusNoContent)
}

func writeUserIdentityError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidUsername), errors.Is(err, service.ErrCannotDeleteSelf), errors.Is(err, service.ErrCannotDeleteSystemAdmin):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrUserNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
	case errors.Is(err, service.ErrUserUsernameExists):
		c.JSON(http.StatusConflict, gin.H{"error": "Username already exists"})
	default:
		logger.Errorf(c.Request.Context(), "User management operation failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "User management operation failed"})
	}
}
