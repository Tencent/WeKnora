package handler

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	stderrors "errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/approval"
	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/mcp"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

// oauthConnectionCleanupTimeout bounds reading the OAuth client registration
// when the callback recycles cached connections.
const oauthConnectionCleanupTimeout = 5 * time.Second

// MCPOAuthHandler exposes the per-user MCP OAuth2 authorization-code flow:
// kicking off authorization (discovery + dynamic client registration + PKCE),
// receiving the provider redirect, reporting authorization status, and
// revoking a user's token.
type MCPOAuthHandler struct {
	oauth      *mcp.OAuthManager
	mcpManager *mcp.MCPManager
	svc        interfaces.MCPServiceService
	gate       *approval.Gate
	// cfg supplies the SPA origin for subpath-aware redirect defaults.
	cfg *config.Config
	// agents resolves the shared agent a borrower is authorizing for.
	agents access.SharedAgentLookup
}

// NewMCPOAuthHandler constructs the handler.
func NewMCPOAuthHandler(
	oauth *mcp.OAuthManager,
	mcpManager *mcp.MCPManager,
	svc interfaces.MCPServiceService,
	gate *approval.Gate,
	cfg *config.Config,
	agents access.SharedAgentLookup,
) *MCPOAuthHandler {
	return &MCPOAuthHandler{oauth: oauth, mcpManager: mcpManager, svc: svc, gate: gate, cfg: cfg, agents: agents}
}

// mcpFrontendRedirectDefault derives the default post-authorization popup
// target from the SPA base: "/<subpath>/" under subpath deployments, "/"
// otherwise. Kept application-relative so it passes validateFrontendRedirect
// without APP_EXTERNAL_URL.
func mcpFrontendRedirectDefault(cfg *config.Config) string {
	base := frontendBaseURLFor(cfg)
	if base == "" {
		return "/"
	}
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		if p := u.EscapedPath(); p != "" && p != "/" {
			return strings.TrimRight(p, "/") + "/"
		}
		return "/"
	}
	// Path-only value (no scheme/host) normalizes to "/<subpath>/".
	if strings.HasPrefix(base, "/") {
		return strings.TrimRight(base, "/") + "/"
	}
	return "/"
}

// scopeTenant returns the workspace that owns the MCP service and the user's
// token for it. That is the caller's own workspace, except when the request
// names a shared agent (agent_id + agent_source_tenant_id): the agent runs
// against its owner's workspace, so the token it reads is stored there, keyed
// by the borrower. Access requires the share and the service being part of the
// agent's explicit MCP preset, so this opens no other service of the owner.
func (h *MCPOAuthHandler) scopeTenant(c *gin.Context, callerTenant uint64, serviceID string) (uint64, error) {
	agentID := strings.TrimSpace(c.Query("agent_id"))
	source, err := types.ParseAgentSourceTenantID(c.Query(types.AgentSourceTenantIDParam))
	if err != nil {
		return 0, errors.NewBadRequestError(err.Error())
	}
	if agentID == "" || source == 0 || source == callerTenant {
		return callerTenant, nil
	}
	agent, err := resolveSharedAgentForRequest(c, agentID, h.agents)
	if err != nil {
		return 0, err
	}
	for _, id := range sharedAgentMCPScope(agent) {
		if id == serviceID {
			return agent.TenantID, nil
		}
	}
	return 0, errors.NewForbiddenError("MCP service is not available through this shared agent")
}

func mcpOAuthPrincipalsFromContext(ctx *gin.Context) (tokenPrincipal types.Principal, gateUserID string) {
	raw, _ := types.PrincipalFromContext(ctx.Request.Context())
	raw = raw.Normalize()
	tokenPrincipal = types.MCPOAuthPrincipalFromContext(ctx.Request.Context())
	if raw.Valid() {
		gateUserID = raw.StorageID()
	}
	return tokenPrincipal, gateUserID
}

type mcpOAuthAuthorizeRequest struct {
	// RedirectURI is the absolute backend callback URL registered with the
	// authorization server (e.g. https://host/api/v1/mcp-services/oauth/callback).
	RedirectURI string `json:"redirect_uri"`
	// FrontendRedirect is where the callback bounces the browser when done
	// (e.g. the MCP settings page). Optional; defaults to the SPA base
	// ("/" without a subpath).
	FrontendRedirect string `json:"frontend_redirect"`
}

// AuthorizeURL begins authorization and returns the URL the browser must open.
//
// AuthorizeURL godoc
// @Summary      发起 MCP OAuth 授权
// @Description  对使用 OAuth 的 MCP 服务执行发现与动态客户端注册，返回浏览器应跳转的授权地址（当前用户维度）
// @Tags         MCP服务
// @Accept       json
// @Produce      json
// @Param        id       path      string                    true  "MCP 服务 ID"
// @Param        request  body      map[string]interface{}    true  "{redirect_uri: string, frontend_redirect?: string}"
// @Success      200      {object}  map[string]interface{}    "{authorization_url: string, authorization_attempt: string}"
// @Failure      400      {object}  errors.AppError
// @Security     Bearer
// @Router       /mcp-services/{id}/oauth/authorize-url [post]
func (h *MCPOAuthHandler) AuthorizeURL(c *gin.Context) {
	ctx := c.Request.Context()
	serviceID := c.Param("id")
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	principal, _ := mcpOAuthPrincipalsFromContext(c)
	if tenantID == 0 || !principal.Valid() {
		c.Error(errors.NewUnauthorizedError("authentication required"))
		return
	}
	tenantID, err := h.scopeTenant(c, tenantID, serviceID)
	if err != nil {
		c.Error(err)
		return
	}

	var req mcpOAuthAuthorizeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	// The redirect is registered with the authorization server and stored for
	// every later user of this service, so it may only name this deployment's
	// own callback. The client picks the value; the server decides whether it
	// is admissible.
	redirectURI, err := mcp.ValidateRedirectURI(req.RedirectURI)
	if err != nil {
		_ = c.Error(errors.NewValidationError(err.Error()))
		return
	}
	req.RedirectURI = redirectURI
	if req.FrontendRedirect == "" {
		req.FrontendRedirect = mcpFrontendRedirectDefault(h.cfg)
	}

	service, err := h.svc.GetMCPServiceByID(ctx, tenantID, serviceID)
	if err != nil || service == nil {
		c.Error(errors.NewNotFoundError("MCP service not found"))
		return
	}
	if !service.AuthConfig.IsOAuth() {
		c.Error(errors.NewValidationError("MCP service is not configured to use OAuth"))
		return
	}

	proof := rand.Text()
	authURL, attemptID, err := h.oauth.StartAuthorization(
		ctx, service, tenantID, principal, req.RedirectURI, req.FrontendRedirect, proof,
	)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"service_id": secutils.SanitizeForLog(serviceID),
		})
		c.Error(errors.NewInternalServerError("failed to start authorization: " + err.Error()))
		return
	}

	setBrowserProof(c, attemptID, proof)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"authorization_url":     authURL,
		"authorization_attempt": attemptID,
	}})
}

// mcpOAuthAssertionMaxBytes caps the assertion request body. Signed JWT
// assertions are a few kilobytes at most.
const mcpOAuthAssertionMaxBytes = 16 << 10

type mcpOAuthAssertionRequest struct {
	// Assertion is the signed JWT presented to the authorization server with
	// the JWT bearer grant, for example an ID-JAG issued for the current user.
	Assertion string `json:"assertion"`
}

// AssertionGrant obtains the current user's token with the JWT bearer grant
// (RFC 7523) instead of the browser authorization code flow. It is for
// applications that run WeKnora behind their own sign-in and call it for
// their users, where no browser can follow an authorization redirect. The
// grant uses the OAuth client already registered for the service, and the
// token is stored exactly like one obtained through the callback.
//
// AssertionGrant godoc
// @Summary      使用断言获取 MCP OAuth 令牌
// @Description  以 JWT Bearer 授权（RFC 7523）提交调用方签发的断言（如 ID-JAG），为当前用户获取并保存令牌，
// @Description  无需浏览器跳转。使用该服务已注册的 OAuth 客户端
// @Tags         MCP服务
// @Accept       json
// @Produce      json
// @Param        id       path      string                  true  "MCP 服务 ID"
// @Param        request  body      map[string]interface{}  true  "{assertion: string}"
// @Success      200      {object}  handler.DataResponse{data=mcp.OAuthAuthorizationStatus}  "与 oauth/status 相同"
// @Failure      400      {object}  errors.AppError         "断言无效或被授权服务器拒绝"
// @Failure      404      {object}  errors.AppError
// @Security     Bearer
// @Router       /mcp-services/{id}/oauth/assertion [post]
func (h *MCPOAuthHandler) AssertionGrant(c *gin.Context) {
	ctx := c.Request.Context()
	serviceID := c.Param("id")
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	principal, _ := mcpOAuthPrincipalsFromContext(c)
	if tenantID == 0 || !principal.Valid() {
		_ = c.Error(errors.NewUnauthorizedError("authentication required"))
		return
	}

	limitJSONBody(c, mcpOAuthAssertionMaxBytes)
	var req mcpOAuthAssertionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		if isRequestBodyTooLarge(err) {
			_ = c.Error(errors.NewBadRequestError("request body is too large"))
			return
		}
		_ = c.Error(errors.NewBadRequestError("invalid request body"))
		return
	}
	req.Assertion = strings.TrimSpace(req.Assertion)
	if req.Assertion == "" {
		_ = c.Error(errors.NewValidationError("assertion is required"))
		return
	}

	service, err := h.svc.GetMCPServiceByID(ctx, tenantID, serviceID)
	if err != nil || service == nil {
		_ = c.Error(errors.NewNotFoundError("MCP service not found"))
		return
	}
	if !service.AuthConfig.IsOAuth() {
		_ = c.Error(errors.NewValidationError("MCP service is not configured to use OAuth"))
		return
	}

	err = h.oauth.AuthorizeWithAssertion(ctx, service, tenantID, principal, req.Assertion)
	if err != nil {
		var rejected *mcp.OAuthGrantRejectedError
		switch {
		case stderrors.Is(err, mcp.ErrOAuthClientNotRegistered):
			_ = c.Error(errors.NewValidationError(err.Error()))
		case stderrors.As(err, &rejected):
			logger.Warnf(ctx, "MCP OAuth assertion rejected: service=%s status=%d code=%s",
				secutils.SanitizeForLog(serviceID), rejected.StatusCode, secutils.SanitizeForLog(rejected.Code))
			_ = c.Error(errors.NewBadRequestError(rejected.Error()))
		default:
			logger.ErrorWithFields(ctx, err, map[string]interface{}{
				"service_id": secutils.SanitizeForLog(serviceID),
			})
			_ = c.Error(errors.NewInternalServerError("failed to obtain token with assertion: " + err.Error()))
		}
		return
	}
	// Recycle connections the same way the callback does, so the user's next
	// call reconnects with the new token.
	if h.mcpManager != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), oauthConnectionCleanupTimeout)
		_ = h.mcpManager.CloseClientsAfterAuthorization(cleanupCtx, tenantID, serviceID, principal)
		cancel()
	}

	status, err := h.oauth.AuthorizationStatus(ctx, tenantID, principal, serviceID)
	if err != nil {
		_ = c.Error(errors.NewInternalServerError("failed to query authorization status: " + err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": status})
}

// Use an independent cookie per attempt so another tab can authorize in parallel.
func browserCookieName(state string) string {
	digest := sha256.Sum256([]byte(state))
	prefix := "wk_mcp_"
	if strings.HasPrefix(mcp.PairOrigin(), "https://") {
		prefix = "__Host-" + prefix
	}
	return fmt.Sprintf("%s%x", prefix, digest[:16])
}

func setBrowserProof(c *gin.Context, state, proof string) {
	age := 600
	if proof == "" {
		age = -1
	}
	c.Header("Cache-Control", "no-store")
	http.SetCookie(c.Writer, &http.Cookie{
		Name: browserCookieName(state), Value: proof, Path: "/", MaxAge: age,
		HttpOnly: true, Secure: strings.HasPrefix(mcp.PairOrigin(), "https://"), SameSite: http.SameSiteLaxMode,
	})
}

// Pair lets a direct-message recipient initiate authorization in their
// browser. Link previews and GET requests never claim an attempt.
func (h *MCPOAuthHandler) Pair(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
	if c.Request.Method == http.MethodGet {
		const form = `<!doctype html><html lang="zh"><meta charset="utf-8">` +
			`<meta name="viewport" content="width=device-width"><title>WeKnora MCP</title>` +
			`<h1>WeKnora MCP 授权</h1>` +
			`<p>仅输入你在私聊中主动申请的配对码。请勿使用他人转发的链接和配对码。</p>` +
			`<form method="post"><label>配对码 <input name="code" ` +
			`inputmode="numeric" pattern="[0-9]{8}" required></label> ` +
			`<button>继续授权</button></form></html>`
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(form))
		return
	}
	if origin := mcp.PairOrigin(); origin == "" || c.GetHeader("Origin") != origin {
		c.Status(http.StatusForbidden)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	target, state, proof, err := h.oauth.PairBrowser(c.Request.Context(), c.Query("ticket"), c.PostForm("code"))
	if err != nil {
		c.String(http.StatusBadRequest, "配对码错误或已过期，请重新申请。")
		return
	}
	setBrowserProof(c, state, proof)
	c.Redirect(http.StatusSeeOther, target)
}

// Callback receives the authorization-server redirect. It is registered as a
// public route and requires both a single-use state and its browser cookie.
// The frontend receives the result in the URL fragment.
//
// Callback godoc
// @Summary      MCP OAuth 回调
// @Description  接收授权服务器回调并完成 code 交换，随后重定向回前端
// @Tags         MCP服务
// @Param        code   query  string  false  "授权码"
// @Param        state  query  string  false  "状态参数"
// @Param        error  query  string  false  "授权错误码"
// @Success      302
// @Router       /mcp-oauth/callback [get]
func (h *MCPOAuthHandler) Callback(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	ctx := c.Request.Context()
	state := strings.TrimSpace(c.Query("state"))
	code := strings.TrimSpace(c.Query("code"))
	providerErr := strings.TrimSpace(c.Query("error"))

	fallbackRedirect := mcpFrontendRedirectDefault(h.cfg)

	if providerErr != "" {
		c.Redirect(http.StatusFound, fallbackRedirect+"#mcp_oauth_error="+urlQueryEscape(providerErr))
		return
	}
	if state == "" || code == "" {
		c.Redirect(http.StatusFound, fallbackRedirect+"#mcp_oauth_error="+urlQueryEscape("missing_code_or_state"))
		return
	}

	issuers, supplied := c.Request.URL.Query()["iss"]
	if supplied && (len(issuers) != 1 || issuers[0] == "") {
		c.Redirect(http.StatusFound, fallbackRedirect+"#mcp_oauth_error=authorization_failed")
		return
	}
	proof, _ := c.Cookie(browserCookieName(state))
	if proof != "" {
		setBrowserProof(c, state, "")
	}
	result, err := h.oauth.CompleteAuthorization(ctx, state, code, proof, c.Query("iss"))
	frontendRedirect := result.FrontendRedirect
	if frontendRedirect == "" {
		frontendRedirect = fallbackRedirect
	}
	if err != nil {
		logger.Warnf(ctx, "MCP OAuth callback failed")
		c.Redirect(http.StatusFound, frontendRedirect+"#mcp_oauth_error="+urlQueryEscape("authorization_failed"))
		return
	}
	// Recycle the authorizing user's connection and any connection built with
	// a replaced OAuth client registration. Other users' connections, and the
	// tool calls in flight on them, are left alone. The browser may leave as
	// soon as it is redirected, which must not cut this short.
	if h.mcpManager != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), oauthConnectionCleanupTimeout)
		_ = h.mcpManager.CloseClientsAfterAuthorization(
			cleanupCtx, result.TenantID, result.ServiceID, result.Principal,
		)
		cancel()
	}
	c.Redirect(http.StatusFound, frontendRedirect+"#mcp_oauth_result=success")
}

// Status reports whether the current user has authorized this service.
//
// Status godoc
// @Summary      查询 MCP OAuth 授权状态
// @Description  返回当前用户的 OAuth Token 生命周期状态；传 authorization_attempt 时只检查本次授权流程
// @Tags         MCP服务
// @Produce      json
// @Param        id   path      string                  true  "MCP 服务 ID"
// @Param        authorization_attempt  query  string  false  "本次授权尝试 ID；传入后不会接受历史 Token"
// @Success      200  {object}  map[string]interface{}  "{authorized: bool, state: string, refresh_available: bool, expires_at?: string}"
// @Security     Bearer
// @Router       /mcp-services/{id}/oauth/status [get]
func (h *MCPOAuthHandler) Status(c *gin.Context) {
	ctx := c.Request.Context()
	serviceID := c.Param("id")
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	principal, _ := mcpOAuthPrincipalsFromContext(c)
	if tenantID == 0 || !principal.Valid() {
		c.Error(errors.NewUnauthorizedError("authentication required"))
		return
	}
	tenantID, err := h.scopeTenant(c, tenantID, serviceID)
	if err != nil {
		c.Error(err)
		return
	}

	attemptID := strings.TrimSpace(c.Query("authorization_attempt"))
	if attemptID != "" {
		authorized, err := h.oauth.IsAuthorizationAttemptComplete(
			ctx, tenantID, principal, serviceID, attemptID,
		)
		if err != nil {
			c.Error(errors.NewInternalServerError("failed to query authorization status: " + err.Error()))
			return
		}
		state := "pending"
		if authorized {
			state = "authorized"
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
			"authorized": authorized,
			"state":      state,
		}})
		return
	}

	status, err := h.oauth.AuthorizationStatus(ctx, tenantID, principal, serviceID)
	if err != nil {
		c.Error(errors.NewInternalServerError("failed to query authorization status: " + err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": status})
}

// Revoke removes the current user's stored token and recycles their connection.
//
// Revoke godoc
// @Summary      撤销 MCP OAuth 授权
// @Description  删除当前用户对指定 MCP 服务的 OAuth 令牌
// @Tags         MCP服务
// @Produce      json
// @Param        id   path  string  true  "MCP 服务 ID"
// @Success      204
// @Security     Bearer
// @Router       /mcp-services/{id}/oauth/token [delete]
func (h *MCPOAuthHandler) Revoke(c *gin.Context) {
	ctx := c.Request.Context()
	serviceID := c.Param("id")
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	principal, _ := mcpOAuthPrincipalsFromContext(c)
	if tenantID == 0 || !principal.Valid() {
		c.Error(errors.NewUnauthorizedError("authentication required"))
		return
	}
	tenantID, err := h.scopeTenant(c, tenantID, serviceID)
	if err != nil {
		c.Error(err)
		return
	}

	if err := h.oauth.Revoke(ctx, tenantID, principal, serviceID); err != nil {
		c.Error(errors.NewInternalServerError("failed to revoke authorization: " + err.Error()))
		return
	}
	// Recycle this user's cached connection so a subsequent call re-authorizes.
	// Other users' connections do not use the revoked token and stay open.
	if h.mcpManager != nil {
		_ = h.mcpManager.CloseClientForPrincipal(serviceID, principal)
	}
	c.Status(http.StatusNoContent)
}

type resolveMCPOAuthBody struct {
	// ServiceID is the MCP service the pending prompt belongs to; used to
	// verify the user actually holds a token before resuming the agent.
	ServiceID string `json:"service_id" binding:"required"`
	// Decision is "authorize" (default) or "cancel" when the user skips OAuth.
	Decision string `json:"decision"`
}

// ResolveMCPOAuth resumes an agent run that paused on an in-conversation OAuth
// prompt. The frontend calls this once the per-user authorization popup has
// completed; the backend verifies a token now exists for (tenant, user,
// service) before unblocking, so a premature/failed authorization does not
// resume the tool into another failure.
//
// ResolveMCPOAuth godoc
// @Summary      完成对话内 MCP OAuth 授权
// @Description  用户在对话中完成 OAuth 授权后调用，校验令牌存在后恢复被暂停的 Agent 工具调用
// @Tags         MCP服务
// @Accept       json
// @Produce      json
// @Param        pending_id  path  string                  true  "待授权 ID"
// @Param        request     body  map[string]interface{}  true  "{service_id: string}"
// @Success      200         {object}  handler.SuccessResponse
// @Failure      400         {object}  errors.AppError
// @Failure      409         {object}  errors.AppError  "用户尚未完成授权"
// @Security     Bearer
// @Router       /agent/mcp-oauth-resolutions/{pending_id} [post]
func (h *MCPOAuthHandler) ResolveMCPOAuth(c *gin.Context) {
	ctx := c.Request.Context()
	pendingID := c.Param("pending_id")
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	principal, gateUserID := mcpOAuthPrincipalsFromContext(c)
	if tenantID == 0 || !principal.Valid() || gateUserID == "" {
		c.Error(errors.NewUnauthorizedError("authentication required"))
		return
	}
	if h.gate == nil {
		c.Error(errors.NewInternalServerError("OAuth gate is not configured"))
		return
	}

	var body resolveMCPOAuthBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.Error(errors.NewBadRequestError(err.Error()))
		return
	}
	serviceID := strings.TrimSpace(body.ServiceID)
	if serviceID == "" {
		c.Error(errors.NewValidationError("service_id is required"))
		return
	}

	decision := strings.TrimSpace(strings.ToLower(body.Decision))
	if decision == "" {
		decision = "authorize"
	}

	switch decision {
	case "cancel", "reject", "skip":
		if err := h.resolveOAuthPrompt(c, tenantID, gateUserID, pendingID, approval.Decision{
			Approved: false,
			Reason:   "user canceled",
		}); err != nil {
			switch {
			case stderrors.Is(err, approval.ErrPendingNotFound):
				c.Error(errors.NewNotFoundError("pending authorization not found or already completed"))
			case stderrors.Is(err, approval.ErrAlreadyResolved):
				c.Error(errors.NewBadRequestError("pending authorization already resolved (timeout / cancel raced your action)"))
			case stderrors.Is(err, approval.ErrTenantMismatch):
				c.Error(errors.NewBadRequestError("workspace mismatch"))
			case stderrors.Is(err, approval.ErrUserMismatch):
				c.Error(errors.NewBadRequestError("user mismatch: only the session owner may resolve this prompt"))
			default:
				logger.ErrorWithFields(ctx, err, map[string]interface{}{
					"pending_id": secutils.SanitizeForLog(pendingID),
				})
				c.Error(errors.NewInternalServerError(err.Error()))
			}
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true})
		return
	case "authorize":
		// continue below
	default:
		c.Error(errors.NewBadRequestError("decision must be authorize or cancel"))
		return
	}

	// Only resume once the user genuinely holds a token; otherwise the retry
	// would just fail again with another authorization-required error.
	tokenTenant, err := h.scopeTenant(c, tenantID, serviceID)
	if err != nil {
		c.Error(err)
		return
	}
	authorized, err := h.oauth.IsAuthorized(ctx, tokenTenant, principal, serviceID)
	if err != nil {
		c.Error(errors.NewInternalServerError("failed to verify authorization: " + err.Error()))
		return
	}
	if !authorized {
		c.Error(errors.NewConflictError("authorization not completed yet for this MCP service"))
		return
	}

	if err := h.resolveOAuthPrompt(c, tenantID, gateUserID, pendingID, approval.Decision{Approved: true}); err != nil {
		switch {
		case stderrors.Is(err, approval.ErrPendingNotFound):
			c.Error(errors.NewNotFoundError("pending authorization not found or already completed"))
		case stderrors.Is(err, approval.ErrAlreadyResolved):
			c.Error(errors.NewBadRequestError("pending authorization already resolved (timeout / cancel raced your action)"))
		case stderrors.Is(err, approval.ErrTenantMismatch):
			c.Error(errors.NewBadRequestError("workspace mismatch"))
		case stderrors.Is(err, approval.ErrUserMismatch):
			c.Error(errors.NewBadRequestError("user mismatch: only the session owner may resolve this prompt"))
		default:
			logger.ErrorWithFields(ctx, err, map[string]interface{}{
				"pending_id": secutils.SanitizeForLog(pendingID),
			})
			c.Error(errors.NewInternalServerError(err.Error()))
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// CancelMCPOAuth lets the user skip an in-conversation OAuth prompt without
// completing authorization. This unblocks the paused agent with a denial.
//
// CancelMCPOAuth godoc
// @Summary      跳过对话内 MCP OAuth 授权
// @Description  用户主动跳过 OAuth 授权，解除 Agent 阻塞
// @Tags         MCP服务
// @Produce      json
// @Param        pending_id  path  string  true  "待授权 ID"
// @Success      200         {object}  handler.SuccessResponse
// @Failure      404         {object}  errors.AppError
// @Security     Bearer
// @Router       /agent/mcp-oauth-resolutions/{pending_id}/cancel [post]
func (h *MCPOAuthHandler) CancelMCPOAuth(c *gin.Context) {
	ctx := c.Request.Context()
	pendingID := c.Param("pending_id")
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	_, gateUserID := mcpOAuthPrincipalsFromContext(c)
	if tenantID == 0 || strings.TrimSpace(gateUserID) == "" {
		c.Error(errors.NewUnauthorizedError("authentication required"))
		return
	}
	if h.gate == nil {
		c.Error(errors.NewInternalServerError("OAuth gate is not configured"))
		return
	}

	if err := h.resolveOAuthPrompt(c, tenantID, gateUserID, pendingID, approval.Decision{
		Approved: false,
		Reason:   "user canceled",
	}); err != nil {
		switch {
		case stderrors.Is(err, approval.ErrPendingNotFound):
			c.Error(errors.NewNotFoundError("pending authorization not found or already completed"))
		case stderrors.Is(err, approval.ErrAlreadyResolved):
			c.Error(errors.NewBadRequestError("pending authorization already resolved (timeout / cancel raced your action)"))
		case stderrors.Is(err, approval.ErrTenantMismatch):
			c.Error(errors.NewBadRequestError("workspace mismatch"))
		case stderrors.Is(err, approval.ErrUserMismatch):
			c.Error(errors.NewBadRequestError("user mismatch: only the session owner may resolve this prompt"))
		default:
			logger.ErrorWithFields(ctx, err, map[string]interface{}{
				"pending_id": secutils.SanitizeForLog(pendingID),
			})
			c.Error(errors.NewInternalServerError(err.Error()))
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// resolveOAuthPrompt records a decision on an in-conversation OAuth prompt.
// The embed routes carry session_id, which pins the prompt to that session.
func (h *MCPOAuthHandler) resolveOAuthPrompt(
	c *gin.Context, tenantID uint64, userID, pendingID string, d approval.Decision,
) error {
	return h.gate.Resolve(c.Request.Context(), approval.ResolveRequest{
		TenantID:  tenantID,
		UserID:    userID,
		SessionID: c.Param("session_id"),
		Kind:      types.AgentPromptKindMCPOAuth,
		PendingID: pendingID,
		Decision:  d,
	})
}
