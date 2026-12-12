package session

import (
	stderrors "errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// SetSessionSecretRequest is the body of PUT /sessions/{id}/secrets/{name}.
type SetSessionSecretRequest struct {
	// Secret is the value sent to mapped MCP services; up to 8 KiB, no
	// control characters. It is never returned.
	Secret string `json:"secret"`
	// ExpiresAt (RFC 3339, optional) must be in the future; after it the
	// secret reads as unset.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// sessionSecretMaxBodyBytes leaves room for an 8 KiB secret, JSON escaping
// and the expiry.
const sessionSecretMaxBodyBytes = 64 << 10

// SetSessionSecrets installs the session secret store. Without it the secret
// routes answer 503.
func (h *Handler) SetSessionSecrets(secrets *service.SessionSecretService) {
	h.sessionSecrets = secrets
}

// ownedSessionForSecrets checks that secrets are enabled and that the caller
// owns the session. Only the owner may read the list or change a secret; the
// admin read path for other users' sessions does not apply.
func (h *Handler) ownedSessionForSecrets(c *gin.Context) (*types.Session, bool) {
	if h.sessionSecrets == nil || !service.SessionSecretsAvailable() {
		_ = c.Error(errors.NewServiceUnavailableError("session secrets are not enabled on this server"))
		return nil, false
	}
	ctx := c.Request.Context()
	id := secutils.SanitizeForLog(c.Param("id"))
	if id == "" {
		_ = c.Error(errors.NewBadRequestError(errors.ErrInvalidSessionID.Error()))
		return nil, false
	}
	session, err := h.sessionService.GetOwnedSession(ctx, id)
	if err != nil {
		if stderrors.Is(err, errors.ErrSessionNotFound) {
			_ = c.Error(errors.NewNotFoundError(err.Error()))
			return nil, false
		}
		logger.ErrorWithFields(ctx, err, nil)
		_ = c.Error(errors.NewInternalServerError(err.Error()))
		return nil, false
	}
	// The legacy session read scope includes tenant-wide rows without an
	// owner. Such rows cannot hold credentials on any one caller's behalf.
	owner := types.SessionOwnerIDFromContext(ctx)
	if owner == "" || session == nil || session.UserID != owner {
		_ = c.Error(errors.NewNotFoundError(errors.ErrSessionNotFound.Error()))
		return nil, false
	}
	return session, true
}

// ListSessionSecrets godoc
// @Summary      列出会话密钥
// @Description  仅会话所有者可列出未过期且可解密的密钥名称、更新时间和过期时间。响应不含密钥值。
// @Tags         会话
// @Produce      json
// @Param        id   path      string  true  "会话ID"
// @Success      200  {object}  map[string]interface{}  "success, data: 以名称为键的 types.SessionSecretStatus"
// @Failure      404  {object}  errors.AppError  "会话不存在"
// @Failure      503  {object}  errors.AppError  "服务器未配置 SYSTEM_AES_KEY"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /sessions/{id}/secrets [get]
func (h *Handler) ListSessionSecrets(c *gin.Context) {
	session, ok := h.ownedSessionForSecrets(c)
	if !ok {
		return
	}
	secrets, err := h.sessionSecrets.List(c.Request.Context(), session.TenantID, session.ID)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": secrets})
}

// SetSessionSecret godoc
// @Summary      设置会话密钥
// @Description  创建或替换会话的一个只写密钥。在 MCP 服务的 auth_config.dynamic_headers 中映射该名称后，
// @Description  调用该服务的工具时以请求头发送此值。仅映射至可信服务，服务不得回显凭据。
// @Description  名称为 1-64 个小写字母、数字或下划线。仅会话所有者可调用。
// @Tags         会话
// @Accept       json
// @Produce      json
// @Param        id       path      string                   true  "会话ID"
// @Param        name     path      string                   true  "密钥名称"
// @Param        request  body      SetSessionSecretRequest  true  "密钥值与可选的过期时间"
// @Success      200      {object}  map[string]interface{}  "success, data: types.SessionSecretStatus（不含值）"
// @Failure      400      {object}  errors.AppError  "请求参数错误"
// @Failure      404      {object}  errors.AppError  "会话不存在"
// @Failure      503      {object}  errors.AppError  "服务器未配置 SYSTEM_AES_KEY"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /sessions/{id}/secrets/{name} [put]
func (h *Handler) SetSessionSecret(c *gin.Context) {
	session, ok := h.ownedSessionForSecrets(c)
	if !ok {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, sessionSecretMaxBodyBytes)
	var body SetSessionSecretRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		// Decoder errors can quote the input, which is the secret itself.
		_ = c.Error(errors.NewBadRequestError("invalid request body"))
		return
	}
	ctx := c.Request.Context()
	name := c.Param("name")
	if err := h.sessionSecrets.Set(ctx, session.TenantID, session.ID, name, body.Secret, body.ExpiresAt); err != nil {
		_ = c.Error(err)
		return
	}
	logger.Infof(ctx, "[session-secrets] set %q on session %s", secutils.SanitizeForLog(name), session.ID)
	secrets, err := h.sessionSecrets.List(ctx, session.TenantID, session.ID)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": secrets[name]})
}

// DeleteSessionSecret godoc
// @Summary      删除会话密钥
// @Description  删除会话的一个密钥。密钥不存在时返回 404。仅会话所有者可调用。
// @Tags         会话
// @Produce      json
// @Param        id    path      string  true  "会话ID"
// @Param        name  path      string  true  "密钥名称"
// @Success      200   {object}  map[string]interface{}  "success: true"
// @Failure      404   {object}  errors.AppError  "会话或密钥不存在"
// @Failure      503   {object}  errors.AppError  "服务器未配置 SYSTEM_AES_KEY"
// @Security     Bearer
// @Security     ApiKeyAuth
// @Router       /sessions/{id}/secrets/{name} [delete]
func (h *Handler) DeleteSessionSecret(c *gin.Context) {
	session, ok := h.ownedSessionForSecrets(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	name := c.Param("name")
	deleted, err := h.sessionSecrets.Delete(ctx, session.ID, name)
	if err != nil {
		_ = c.Error(err)
		return
	}
	if !deleted {
		_ = c.Error(errors.NewNotFoundError("session secret not found"))
		return
	}
	logger.Infof(ctx, "[session-secrets] deleted %q on session %s", secutils.SanitizeForLog(name), session.ID)
	c.JSON(http.StatusOK, gin.H{"success": true})
}
