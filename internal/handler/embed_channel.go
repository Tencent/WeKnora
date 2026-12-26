package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/embedpolicy"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/handler/session"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/storageurl"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// EmbedChannelHandler manages web embed channel CRUD and public embed endpoints.
type EmbedChannelHandler struct {
	embedSvc          interfaces.EmbedChannelService
	sessionService    interfaces.SessionService
	sessionHandler    *session.Handler
	messageHandler    *MessageHandler
	suggestionHandler *MessageSuggestionHandler
	mcpOAuthHandler   *MCPOAuthHandler
	mcpServiceHandler *MCPServiceHandler
	redis             *redis.Client
}

func NewEmbedChannelHandler(
	embedSvc interfaces.EmbedChannelService,
	sessionService interfaces.SessionService,
	sessionHandler *session.Handler,
	messageHandler *MessageHandler,
	suggestionHandler *MessageSuggestionHandler,
	mcpOAuthHandler *MCPOAuthHandler,
	mcpServiceHandler *MCPServiceHandler,
	redisClient *redis.Client,
) *EmbedChannelHandler {
	return &EmbedChannelHandler{
		embedSvc:          embedSvc,
		sessionService:    sessionService,
		sessionHandler:    sessionHandler,
		messageHandler:    messageHandler,
		suggestionHandler: suggestionHandler,
		mcpOAuthHandler:   mcpOAuthHandler,
		mcpServiceHandler: mcpServiceHandler,
		redis:             redisClient,
	}
}

type embedChannelRequest struct {
	Name                   string   `json:"name"`
	Enabled                *bool    `json:"enabled"`
	AllowedOrigins         []string `json:"allowed_origins"`
	WelcomeMessage         string   `json:"welcome_message"`
	RateLimitPerMinute     int      `json:"rate_limit_per_minute"`
	RateLimitPerDay        int      `json:"rate_limit_per_day"`
	PrimaryColor           string   `json:"primary_color"`
	PageTitle              string   `json:"page_title"`
	HeaderTitleMode        string   `json:"header_title_mode"`
	ShowSuggestedQuestions *bool    `json:"show_suggested_questions"`
	WidgetPosition         string   `json:"widget_position"`
	AllowWebSearch         *bool    `json:"allow_web_search"`
	AllowFileUpload        *bool    `json:"allow_file_upload"`
	DefaultLocale          *string  `json:"default_locale"`
	WebhookURL             *string  `json:"webhook_url"`
	WebhookSecret          *string  `json:"webhook_secret"`
	AgentID                *string  `json:"agent_id"`
}

// isProductionMode reports whether the server runs in a hardened (release) mode.
func isProductionMode() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("GIN_MODE")), "release")
}

func stringOrEmpty(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// validateAllowedOrigins validates host-page origins before using them in CSP.
func validateAllowedOrigins(origins []string) error {
	if len(origins) == 0 {
		return fmt.Errorf("at least one allowed origin is required")
	}
	count := 0
	for _, raw := range origins {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		pattern, err := embedpolicy.NormalizePattern(raw)
		if err != nil {
			return err
		}
		if pattern == "*" && isProductionMode() {
			return fmt.Errorf("wildcard origin '*' is not allowed in production")
		}
		count++
	}
	if count == 0 {
		return fmt.Errorf("at least one allowed origin is required")
	}
	return nil
}

func (h *EmbedChannelHandler) CreateEmbedChannel(c *gin.Context) {
	agentID := secutils.SanitizeForLog(c.Param("id"))
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	var req embedChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := validateAllowedOrigins(req.AllowedOrigins); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	originsJSON, _ := json.Marshal(req.AllowedOrigins)
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	showSuggested := true
	if req.ShowSuggestedQuestions != nil {
		showSuggested = *req.ShowSuggestedQuestions
	}
	allowWebSearch := false
	if req.AllowWebSearch != nil {
		allowWebSearch = *req.AllowWebSearch
	}
	allowFileUpload := false
	if req.AllowFileUpload != nil {
		allowFileUpload = *req.AllowFileUpload
	}
	ch, token, err := h.embedSvc.Create(c.Request.Context(), tenantID, agentID, &types.EmbedChannel{
		Name:                   req.Name,
		Enabled:                enabled,
		AllowedOrigins:         originsJSON,
		WelcomeMessage:         req.WelcomeMessage,
		RateLimitPerMinute:     req.RateLimitPerMinute,
		RateLimitPerDay:        req.RateLimitPerDay,
		PrimaryColor:           req.PrimaryColor,
		PageTitle:              req.PageTitle,
		HeaderTitleMode:        req.HeaderTitleMode,
		ShowSuggestedQuestions: showSuggested,
		WidgetPosition:         req.WidgetPosition,
		AllowWebSearch:         allowWebSearch,
		AllowFileUpload:        allowFileUpload,
		DefaultLocale:          types.NormalizeEmbedDefaultLocale(stringOrEmpty(req.DefaultLocale)),
	})
	if err != nil {
		writeEmbedMgmtError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"data":    embedChannelResponse(ch, token),
	})
}

func (h *EmbedChannelHandler) ListEmbedChannels(c *gin.Context) {
	agentID := secutils.SanitizeForLog(c.Param("id"))
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	rows, err := h.embedSvc.ListByAgent(c.Request.Context(), tenantID, agentID)
	if err != nil {
		writeEmbedMgmtError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": embedChannelsResponse(rows)})
}

// ListAllEmbedChannels lists every embed channel in the current tenant, across
// agents, for sidebar session grouping. Publish tokens are never included.
func (h *EmbedChannelHandler) ListAllEmbedChannels(c *gin.Context) {
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	rows, err := h.embedSvc.ListByTenant(c.Request.Context(), tenantID)
	if err != nil {
		writeEmbedMgmtError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": embedChannelsResponse(rows)})
}

func embedChannelsResponse(rows []*types.EmbedChannel) []gin.H {
	data := make([]gin.H, 0, len(rows))
	for _, ch := range rows {
		data = append(data, embedChannelResponse(ch, ""))
	}
	return data
}

func (h *EmbedChannelHandler) UpdateEmbedChannel(c *gin.Context) {
	channelID := secutils.SanitizeForLog(c.Param("channel_id"))
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	var req embedChannelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// Only validate when the caller intends to change the allowlist. A nil slice
	// means "leave unchanged"; a present slice must still be a valid allowlist.
	if req.AllowedOrigins != nil {
		if err := validateAllowedOrigins(req.AllowedOrigins); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	if req.WebhookURL != nil {
		if err := service.ValidateEmbedWebhookURL(*req.WebhookURL); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	// json.Marshal(nil) yields "null", which the service would store and read
	// back as an empty allowlist that denies every origin. Leave it nil.
	var originsJSON []byte
	if req.AllowedOrigins != nil {
		originsJSON, _ = json.Marshal(req.AllowedOrigins)
	}
	update := &types.EmbedChannel{
		Name:               req.Name,
		AllowedOrigins:     originsJSON,
		WelcomeMessage:     req.WelcomeMessage,
		RateLimitPerMinute: req.RateLimitPerMinute,
		RateLimitPerDay:    req.RateLimitPerDay,
		PrimaryColor:       req.PrimaryColor,
		PageTitle:          req.PageTitle,
		HeaderTitleMode:    req.HeaderTitleMode,
		WidgetPosition:     req.WidgetPosition,
	}
	if req.AgentID != nil {
		update.AgentID = strings.TrimSpace(*req.AgentID)
	}
	ch, err := h.embedSvc.Update(c.Request.Context(), tenantID, channelID, update, req.Enabled, req.ShowSuggestedQuestions, req.AllowWebSearch, req.AllowFileUpload, req.DefaultLocale, req.WebhookURL, req.WebhookSecret)
	if err != nil {
		writeEmbedMgmtError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": embedChannelResponse(ch, "")})
}

func (h *EmbedChannelHandler) DeleteEmbedChannel(c *gin.Context) {
	channelID := secutils.SanitizeForLog(c.Param("channel_id"))
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	if err := h.embedSvc.Delete(c.Request.Context(), tenantID, channelID); err != nil {
		writeEmbedMgmtError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *EmbedChannelHandler) RotateEmbedToken(c *gin.Context) {
	channelID := secutils.SanitizeForLog(c.Param("channel_id"))
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	ch, token, err := h.embedSvc.RotateToken(c.Request.Context(), tenantID, channelID)
	if err != nil {
		writeEmbedMgmtError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": embedChannelResponse(ch, token)})
}

func (h *EmbedChannelHandler) IssuePreviewSession(c *gin.Context) {
	channelID := secutils.SanitizeForLog(c.Param("channel_id"))
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	sessionToken, expiresIn, err := h.embedSvc.IssuePreviewSession(c.Request.Context(), tenantID, channelID)
	if err != nil {
		if errors.Is(err, service.ErrEmbedChannelDisabled) {
			c.JSON(http.StatusForbidden, gin.H{"error": "embed channel is disabled"})
			return
		}
		writeEmbedMgmtError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"session_token": sessionToken,
			"expires_in":    expiresIn,
		},
	})
}

const (
	embedExchangeJSONMaxBytes      = 4 << 10
	defaultEmbedVisitorSessionList = 30
	maxEmbedVisitorSessionList     = 50
)

type embedExchangeRequest struct {
	VisitorID string `json:"visitor_id"`
}

func parseEmbedExchangeVisitorID(c *gin.Context) (string, int, string) {
	headerVisitor := strings.TrimSpace(c.GetHeader(types.EmbedVisitorHeader))
	var bodyVisitor string
	if c.Request.Body != nil {
		limitJSONBody(c, embedExchangeJSONMaxBytes)
		raw, err := io.ReadAll(c.Request.Body)
		if err != nil {
			if isRequestBodyTooLarge(err) {
				return "", http.StatusRequestEntityTooLarge, "request body is too large"
			}
			return "", http.StatusBadRequest, "invalid request body"
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			var req embedExchangeRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return "", http.StatusBadRequest, "invalid json"
			}
			bodyVisitor = strings.TrimSpace(req.VisitorID)
		}
	}
	if bodyVisitor != "" && headerVisitor != "" && bodyVisitor != headerVisitor {
		return "", http.StatusBadRequest, "conflicting visitor_id in body and X-Embed-Visitor header"
	}
	visitorID := bodyVisitor
	if visitorID == "" {
		visitorID = headerVisitor
	}
	if visitorID != "" {
		if err := types.ValidateEmbedVisitorID(visitorID); err != nil {
			return "", http.StatusBadRequest, "invalid embed visitor id"
		}
	}
	return visitorID, 0, ""
}

func (h *EmbedChannelHandler) ExchangeEmbedSession(c *gin.Context) {
	ctx := c.Request.Context()
	ch, ok := middleware.EmbedChannelFromContext(ctx)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	// Only the long-lived publish token may mint session tokens. Accepting a
	// session token here would let a holder renew it indefinitely without ever
	// re-presenting the publish token.
	if auth := strings.TrimSpace(c.GetHeader("Authorization")); !strings.HasPrefix(auth, "Embed ") ||
		service.IsEmbedSessionToken(strings.TrimPrefix(auth, "Embed ")) {
		c.JSON(http.StatusForbidden, gin.H{"error": "publish token required"})
		return
	}
	visitorID, statusCode, errMsg := parseEmbedExchangeVisitorID(c)
	if statusCode != 0 {
		c.JSON(statusCode, gin.H{"error": errMsg})
		return
	}
	sessionToken, expiresIn, err := h.embedSvc.IssueSessionToken(ctx, ch.ID, visitorID)
	if err != nil {
		if errors.Is(err, service.ErrEmbedSessionUnavailable) {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "session tokens unavailable"})
			return
		}
		if errors.Is(err, service.ErrEmbedVisitorInvalid) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid embed visitor id"})
			return
		}
		logger.ErrorWithFields(ctx, err, nil)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to issue session token"})
		return
	}
	data := gin.H{
		"session_token": sessionToken,
		"expires_in":    expiresIn,
	}
	if visitorID != "" {
		data["visitor_id"] = visitorID
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    data,
	})
}

func (h *EmbedChannelHandler) GetEmbedConfig(c *gin.Context) {
	ctx := c.Request.Context()
	ch, ok := middleware.EmbedChannelFromContext(ctx)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	cfg := h.embedSvc.PublicConfig(ctx, ch)
	if boundVisitorID := types.EmbedBoundVisitorIDFromContext(ctx); boundVisitorID != "" {
		cfg.VisitorID = boundVisitorID
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": cfg})
}

func (h *EmbedChannelHandler) GetEmbedChunk(c *gin.Context) {
	ch, ok := middleware.EmbedChannelFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	chunkID := secutils.SanitizeForLog(c.Param("chunk_id"))
	if chunkID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "chunk_id is required"})
		return
	}
	chunk, err := h.embedSvc.EmbedChunk(c.Request.Context(), ch, chunkID)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrEmbedChunkForbidden):
			c.JSON(http.StatusForbidden, gin.H{"error": "chunk not accessible"})
		case errors.Is(err, service.ErrEmbedChunkNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "chunk not found"})
		default:
			logger.Error(c.Request.Context(), "embed chunk lookup failed", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load chunk"})
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": chunk})
}

// GetEmbedWikiPage serves a wiki page cited in an embed answer. Embed
// visitors hold no admin login, so the Bearer-gated
// /knowledgebase/:kb_id/wiki/pages/:slug route always 401s for them; this
// channel-scoped read reuses the Embed session token and the same KB scope
// as GetEmbedChunk.
func (h *EmbedChannelHandler) GetEmbedWikiPage(c *gin.Context) {
	ch, ok := middleware.EmbedChannelFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	kbID := secutils.SanitizeForLog(c.Param("kb_id"))
	if kbID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "kb_id is required"})
		return
	}
	slug := getSlugParam(c)
	if slug == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "page slug is required"})
		return
	}
	page, err := h.embedSvc.EmbedWikiPage(c.Request.Context(), ch, kbID, slug)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrEmbedWikiPageForbidden):
			c.JSON(http.StatusForbidden, gin.H{"error": "wiki page not accessible"})
		case errors.Is(err, service.ErrEmbedWikiPageNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "wiki page not found"})
		default:
			logger.Error(c.Request.Context(), "embed wiki page lookup failed", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load wiki page"})
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": page})
}

func (h *EmbedChannelHandler) GetEmbedSuggestedQuestions(c *gin.Context) {
	ch, ok := middleware.EmbedChannelFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if !ch.ShowSuggestedQuestions {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"questions": []types.SuggestedQuestion{}}})
		return
	}
	// limit == 0 signals "unspecified" so the channel agent's starter count
	// applies. A provided value is honored up to the embed cap.
	limit := 0
	if raw := c.Query("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
			if limit > 12 {
				limit = 12
			}
		}
	}
	questions, err := h.embedSvc.SuggestedQuestions(c.Request.Context(), ch, limit)
	if err != nil {
		logger.Error(c.Request.Context(), "embed suggested questions failed", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load suggested questions"})
		return
	}
	if questions == nil {
		questions = []types.SuggestedQuestion{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"questions": questions}})
}

// ListEmbedSessions returns the chat sessions owned by a host-bound visitor
// within this embed channel, along with freshly signed handles so the visitor
// can restore history after re-login or across devices without localStorage.
func (h *EmbedChannelHandler) ListEmbedSessions(c *gin.Context) {
	if len(secutils.SystemHMACKey()) == 0 {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "embed session signing key is not configured: set SYSTEM_SIGNING_KEY on the server",
		})
		return
	}
	ctx := c.Request.Context()
	ch, ok := middleware.EmbedChannelFromContext(ctx)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	boundVisitorID := types.EmbedBoundVisitorIDFromContext(ctx)
	if boundVisitorID == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "visitor-bound session token required"})
		return
	}
	limit := defaultEmbedVisitorSessionList
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
			if limit > maxEmbedVisitorSessionList {
				limit = maxEmbedVisitorSessionList
			}
		}
	}
	ownerID := types.EmbedUserPrincipal(ch.TenantID, ch.ID, boundVisitorID).StorageID()
	rows, err := h.sessionService.ListEmbedVisitorSessions(
		ctx, ch.TenantID, ownerID, service.EmbedSessionDescription(ch.ID), limit,
	)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list sessions"})
		return
	}
	sessions := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		if row == nil || strings.TrimSpace(row.ID) == "" {
			continue
		}
		sessions = append(sessions, gin.H{
			"id":           row.ID,
			"sig":          service.SignEmbedSessionHandleForVisitor(ch, row.ID, boundVisitorID),
			"title":        row.Title,
			"has_messages": row.HasMessages,
			"created_at":   row.CreatedAt,
			"updated_at":   row.UpdatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"sessions": sessions,
		},
	})
}

func (h *EmbedChannelHandler) CreateEmbedSession(c *gin.Context) {
	if len(secutils.SystemHMACKey()) == 0 {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "embed session signing key is not configured: set SYSTEM_SIGNING_KEY on the server",
		})
		return
	}
	ctx := c.Request.Context()
	ch, ok := middleware.EmbedChannelFromContext(ctx)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	boundVisitorID := types.EmbedBoundVisitorIDFromContext(ctx)
	// Leave Title empty so the first visitor message triggers the same async
	// title generation as normal chat (see setupSSEStream in session/qa.go).
	// Channel display name belongs on the embed page chrome, not every session row.
	createdSession := &types.Session{
		TenantID:    tenantID,
		Title:       "",
		Description: service.EmbedSessionDescription(ch.ID),
	}
	if boundVisitorID != "" {
		principal := types.EmbedUserPrincipal(tenantID, ch.ID, boundVisitorID)
		createdSession.UserID = principal.StorageID()
		ctx = types.WithPrincipalAuthSource(types.WithPrincipal(ctx, principal), types.AuthSourceEmbed)
	}
	created, err := h.sessionService.CreateSession(ctx, createdSession)
	if err != nil {
		logger.ErrorWithFields(ctx, err, nil)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create session"})
		return
	}
	if boundVisitorID != "" {
		ownerID := types.EmbedUserPrincipal(tenantID, ch.ID, boundVisitorID).StorageID()
		if strings.TrimSpace(created.UserID) != ownerID {
			if err := h.sessionService.SetSessionOwnerID(ctx, tenantID, created.ID, ownerID); err != nil {
				logger.ErrorWithFields(ctx, err, nil)
				c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to bind session owner"})
				return
			}
			created.UserID = ownerID
			created.OwnerAuthSource = types.AuthSourceForBoundOwnerID(ownerID)
		}
		sig := service.SignEmbedSessionHandleForVisitor(ch, created.ID, boundVisitorID)
		c.JSON(http.StatusCreated, gin.H{"success": true, "data": gin.H{"id": created.ID, "sig": sig}})
		return
	}
	ownerID := types.EmbedSessionPrincipal(tenantID, ch.ID, created.ID).StorageID()
	if err := h.sessionService.SetSessionOwnerID(ctx, tenantID, created.ID, ownerID); err != nil {
		logger.Warnf(ctx, "failed to assign embed session owner for %s: %v", created.ID, err)
	} else {
		created.UserID = ownerID
		created.OwnerAuthSource = types.AuthSourceForBoundOwnerID(ownerID)
	}
	// Hand back a signed handle bound to this session; the widget must echo it
	// (X-Embed-Session header) on every subsequent load/chat call.
	sig := service.SignEmbedSessionHandle(ch, created.ID)
	c.JSON(http.StatusCreated, gin.H{"success": true, "data": gin.H{"id": created.ID, "sig": sig}})
}

func (h *EmbedChannelHandler) EmbedKnowledgeChat(c *gin.Context) {
	h.delegateEmbedChat(c, false)
}

func (h *EmbedChannelHandler) EmbedAgentChat(c *gin.Context) {
	h.delegateEmbedChat(c, true)
}

func (h *EmbedChannelHandler) EmbedLoadMessages(c *gin.Context) {
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	h.messageHandler.LoadMessages(c)
}

func (h *EmbedChannelHandler) EmbedStopSession(c *gin.Context) {
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	h.sessionHandler.StopSession(c)
}

// EmbedDeleteSession applies the normal session deletion lifecycle to a signed
// embed session. The delegated handler still enforces the session owner.
func (h *EmbedChannelHandler) EmbedDeleteSession(c *gin.Context) {
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	// The normal session route uses :id, while embed routes use :session_id.
	c.Params = append(c.Params, gin.Param{Key: "id", Value: c.Param("session_id")})
	h.sessionHandler.DeleteSession(c)
}

func (h *EmbedChannelHandler) EmbedEnsureMessageSuggestions(c *gin.Context) {
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	ch, _ := middleware.EmbedChannelFromContext(c.Request.Context())
	if ch == nil || !ch.ShowSuggestedQuestions || h.suggestionHandler == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
			"status": "suppressed", "suppression_reason": "channel_disabled", "questions": []any{},
		}})
		return
	}
	h.suggestionHandler.Ensure(c)
}

func (h *EmbedChannelHandler) EmbedGetMessageSuggestions(c *gin.Context) {
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	ch, _ := middleware.EmbedChannelFromContext(c.Request.Context())
	if ch == nil || !ch.ShowSuggestedQuestions || h.suggestionHandler == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
			"status": "suppressed", "suppression_reason": "channel_disabled", "questions": []any{},
		}})
		return
	}
	h.suggestionHandler.Get(c)
}

func (h *EmbedChannelHandler) EmbedRecordSuggestionEvent(c *gin.Context) {
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	if h.suggestionHandler == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "suggestion service unavailable"})
		return
	}
	h.suggestionHandler.RecordEvent(c)
}

func (h *EmbedChannelHandler) EmbedResolveMCPOAuth(c *gin.Context) {
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	if h.mcpOAuthHandler == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "oauth handler unavailable"})
		return
	}
	h.mcpOAuthHandler.ResolveMCPOAuth(c)
}

func (h *EmbedChannelHandler) EmbedCancelMCPOAuth(c *gin.Context) {
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	if h.mcpOAuthHandler == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "oauth handler unavailable"})
		return
	}
	h.mcpOAuthHandler.CancelMCPOAuth(c)
}

// ensureChannelMCPService refuses an MCP service the channel's agent cannot
// use. EmbedAuth only proves the visitor belongs to the channel, and the
// delegated OAuth handler looks services up by workspace alone — so without
// this check any channel visitor could start (or inspect) an authorization for
// another agent's MCP service in the same tenant.
func (h *EmbedChannelHandler) ensureChannelMCPService(c *gin.Context) error {
	ch, ok := middleware.EmbedChannelFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return apperrors.NewUnauthorizedError("unauthorized")
	}
	serviceID := strings.TrimSpace(c.Param("id"))
	allowed, err := h.embedSvc.EmbedMCPServiceAllowed(c.Request.Context(), ch, serviceID)
	if err != nil {
		logger.Error(c.Request.Context(), "embed MCP service scope lookup failed", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "failed to verify MCP service"})
		return apperrors.NewInternalServerError("failed to verify MCP service")
	}
	if !allowed {
		c.JSON(http.StatusNotFound, gin.H{"error": "MCP service not found"})
		return apperrors.NewNotFoundError("MCP service not found")
	}
	return nil
}

func (h *EmbedChannelHandler) EmbedMCPOAuthAuthorizeURL(c *gin.Context) {
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	if err := h.ensureChannelMCPService(c); err != nil {
		return
	}
	if h.mcpOAuthHandler == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "oauth handler unavailable"})
		return
	}
	h.mcpOAuthHandler.AuthorizeURL(c)
}

func (h *EmbedChannelHandler) EmbedMCPOAuthStatus(c *gin.Context) {
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	if err := h.ensureChannelMCPService(c); err != nil {
		return
	}
	if h.mcpOAuthHandler == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "oauth handler unavailable"})
		return
	}
	h.mcpOAuthHandler.Status(c)
}

func (h *EmbedChannelHandler) EmbedResolveToolApproval(c *gin.Context) {
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	if h.mcpServiceHandler == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tool approval handler unavailable"})
		return
	}
	h.mcpServiceHandler.ResolveToolApproval(c)
}

// EmbedResolveAgentPrompt answers a prompt raised in the visitor's session.
func (h *EmbedChannelHandler) EmbedResolveAgentPrompt(c *gin.Context) {
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	if h.mcpServiceHandler == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "agent prompt handler unavailable"})
		return
	}
	h.mcpServiceHandler.ResolveAgentPrompt(c)
}

type embedWebhookEventRequest struct {
	Type      string `json:"type"`
	SessionID string `json:"session_id"`
	Query     string `json:"query"`
	Content   string `json:"content"`
}

// EmbedRelayWebhookEvent forwards a visitor chat event to the channel webhook URL.
func (h *EmbedChannelHandler) EmbedRelayWebhookEvent(c *gin.Context) {
	ch, ok := middleware.EmbedChannelFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	if err := h.ensureEmbedSession(c); err != nil {
		return
	}
	var req embedWebhookEventRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	eventType := strings.TrimSpace(req.Type)
	switch eventType {
	case "message_sent", "message_received":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported event type"})
		return
	}
	payload := map[string]any{}
	if q := strings.TrimSpace(req.Query); q != "" {
		payload["query"] = q
	}
	if content := strings.TrimSpace(req.Content); content != "" {
		payload["content"] = content
	}
	sessionID := secutils.SanitizeForLog(c.Param("session_id"))
	if bodySessionID := strings.TrimSpace(req.SessionID); bodySessionID != "" && bodySessionID != sessionID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "session_id mismatch"})
		return
	}
	service.DispatchEmbedWebhook(ch, eventType, sessionID, payload)
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *EmbedChannelHandler) delegateEmbedChat(c *gin.Context, agentMode bool) {
	ch, ok := middleware.EmbedChannelFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	patched, ok := h.readEmbedChatPayload(c, ch, agentMode)
	if !ok {
		return
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(patched))
	c.Request.ContentLength = int64(len(patched))
	if agentMode && ch.AgentID != types.BuiltinQuickAnswerID {
		h.sessionHandler.AgentQA(c)
		return
	}
	h.sessionHandler.KnowledgeQA(c)
}

// readEmbedChatPayload caps the visitor's body, checks the session, and merges
// the channel's constraints into the payload. ok is false when it already wrote
// the response.
//
// The cap goes on before anything reads the stream. patchEmbedChatPayload
// buffers the whole body to rewrite it, and these routes are anonymous: the
// publish token is public, so anyone holding it reaches that read without an
// account. The delegated QA handler caps its own read, but that read sees the
// rewritten payload, so the visitor's bytes were already buffered here.
func (h *EmbedChannelHandler) readEmbedChatPayload(
	c *gin.Context, ch *types.EmbedChannel, agentMode bool,
) ([]byte, bool) {
	limitJSONBody(c, embedChatJSONMaxBytes)
	if err := h.ensureEmbedSession(c); err != nil {
		return nil, false
	}
	patched, err := patchEmbedChatPayload(c.Request.Body, ch, agentMode)
	if err != nil {
		switch {
		case isRequestBodyTooLarge(err):
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body is too large"})
		case errors.Is(err, errInvalidEmbedChatBody):
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		case errors.Is(err, errInvalidEmbedChatJSON):
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to prepare request"})
		}
		return nil, false
	}
	return patched, true
}

func (h *EmbedChannelHandler) ensureEmbedSession(c *gin.Context) error {
	ch, ok := middleware.EmbedChannelFromContext(c.Request.Context())
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return apperrors.NewUnauthorizedError("unauthorized")
	}
	sessionID := secutils.SanitizeForLog(c.Param("session_id"))
	if sessionID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "session_id is required"})
		return apperrors.NewBadRequestError("session_id is required")
	}
	sess, err := h.sessionService.GetSessionByID(c.Request.Context(), ch.TenantID, sessionID)
	if err != nil || sess == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "session not found"})
		return apperrors.NewNotFoundError("session not found")
	}
	marker := service.EmbedSessionDescription(ch.ID)
	if sess.TenantID != ch.TenantID || sess.Description != marker {
		c.JSON(http.StatusForbidden, gin.H{"error": "session not allowed for this embed channel"})
		return apperrors.NewForbiddenError("session not allowed")
	}
	ctx := c.Request.Context()
	boundVisitorID := types.EmbedBoundVisitorIDFromContext(ctx)
	sig := c.GetHeader("X-Embed-Session")
	var principal types.Principal
	if boundVisitorID != "" {
		// Host-bound visitor mode: the server-verified visitor ID in the ems_
		// grant is authoritative. Use the dedicated embed_user principal so an
		// anonymous browser spoofing X-Embed-Visitor (embed_visitor) can never
		// collide with this user's sessions or MCP OAuth tokens.
		principal = types.EmbedUserPrincipal(ch.TenantID, ch.ID, boundVisitorID)
		if strings.TrimSpace(sess.UserID) != principal.StorageID() {
			c.JSON(http.StatusForbidden, gin.H{"error": "session does not belong to this visitor"})
			return apperrors.NewForbiddenError("session does not belong to this visitor")
		}
		if !service.VerifyEmbedSessionHandleForVisitor(ch, sessionID, boundVisitorID, sig) {
			c.JSON(http.StatusForbidden, gin.H{"error": "session signature invalid"})
			return apperrors.NewForbiddenError("session signature invalid")
		}
		ctx = types.WithEmbedVisitorID(ctx, boundVisitorID)
	} else {
		// Anonymous mode: never allow an unbound token to access a session
		// owned by a host-bound user.
		trimmedOwner := strings.TrimSpace(sess.UserID)
		if strings.HasPrefix(trimmedOwner, types.PrincipalEmbedUser+":") ||
			strings.HasPrefix(trimmedOwner, types.PrincipalEmbedVisitor+":") {
			c.JSON(http.StatusForbidden, gin.H{"error": "session requires visitor-bound authentication"})
			return apperrors.NewForbiddenError("session requires visitor-bound authentication")
		}
		ownerID := types.EmbedSessionPrincipal(ch.TenantID, ch.ID, sessionID).StorageID()
		if strings.TrimSpace(sess.UserID) == "" {
			if err := h.sessionService.SetSessionOwnerID(ctx, ch.TenantID, sessionID, ownerID); err != nil {
				logger.Warnf(ctx, "failed to backfill embed session owner for %s: %v", sessionID, err)
			}
		}
		// Require the signed handle minted at creation. This is the per-visitor
		// authorization secret: knowing the session id alone (e.g. from a leaked
		// access log) is insufficient without the matching signature.
		if !service.VerifyEmbedSessionHandle(ch, sessionID, sig) {
			c.JSON(http.StatusForbidden, gin.H{"error": "session signature invalid"})
			return apperrors.NewForbiddenError("session signature invalid")
		}
		principal = types.EmbedSessionPrincipal(ch.TenantID, ch.ID, sessionID)
		if visitorID := strings.TrimSpace(c.GetHeader(types.EmbedVisitorHeader)); visitorID != "" {
			if err := types.ValidateEmbedVisitorID(visitorID); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid embed visitor id"})
				return apperrors.NewBadRequestError("invalid embed visitor id")
			}
			ctx = types.WithEmbedVisitorID(ctx, visitorID)
		}
	}
	c.Set(types.PrincipalContextKey.String(), principal)
	// Embed visitors are not WeKnora accounts, so every delegated handler must
	// keep returning `resource://` handles: their images stay behind the
	// channel-scoped /embed/:channel_id/files proxy instead of being handed out
	// as shareable, credential-free URLs. Pinning it here covers both the
	// `?resource_urls=public` query parameter and a deployment-wide
	// RESOURCE_URL_MODE=public default.
	ctx = storageurl.WithForcedHandleMode(types.WithPrincipalAuthSource(
		types.WithPrincipal(ctx, principal), types.AuthSourceEmbed,
	))
	c.Request = c.Request.WithContext(ctx)
	return nil
}

var (
	errInvalidEmbedChatBody = errors.New("invalid embed chat request body")
	errInvalidEmbedChatJSON = errors.New("invalid embed chat json")
)

// patchEmbedChatPayload merges embed-channel constraints into the client QA body.
func patchEmbedChatPayload(body io.Reader, ch *types.EmbedChannel, agentMode bool) ([]byte, error) {
	raw, err := io.ReadAll(body)
	if err != nil {
		// Keep the read error reachable: an oversized body arrives as
		// http.MaxBytesError, and the caller answers it with a size limit
		// rather than "invalid request body".
		return nil, fmt.Errorf("%w: %w", errInvalidEmbedChatBody, err)
	}
	var payload map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, fmt.Errorf("%w: %v", errInvalidEmbedChatJSON, err)
		}
	}
	if payload == nil {
		payload = make(map[string]any)
	}
	payload["agent_id"] = ch.AgentID
	// The channel's agent belongs to the channel's workspace; a visitor-supplied
	// source workspace would switch it to another workspace's share of that ID.
	delete(payload, types.AgentSourceTenantIDParam)
	payload["knowledge_base_ids"] = []string{}
	// Visitors are anonymous and run as Viewer of the whole channel workspace.
	// Explicit targets (documents, tags, @mentions) and a model override are
	// only honored within an agent's scope for shared agents, so for a
	// channel's own agent they would reach any KB or model of the workspace by
	// ID. A question origin selects a KB like an @mention for agents that
	// retrieve only when mentioned. The widget never sends any of them;
	// retrieval follows the channel agent. (suggestion_attribution is sent,
	// and is validated against the session's recorded suggestions.)
	payload["knowledge_ids"] = []string{}
	payload["tag_ids"] = []string{}
	payload["mentioned_items"] = []any{}
	payload["skill_names"] = []string{}
	delete(payload, "summary_model_id")
	delete(payload, "question_origin")
	delete(payload, "page_context")
	clientWebSearch := false
	if v, ok := payload["web_search_enabled"].(bool); ok {
		clientWebSearch = v
	}
	// Channel allow_web_search only exposes the visitor toggle; the client must opt in.
	payload["web_search_enabled"] = ch.AllowWebSearch && clientWebSearch
	if !ch.AllowFileUpload {
		delete(payload, "images")
		delete(payload, "attachment_uploads")
		delete(payload, "attachment_ids")
	}
	payload["mcp_service_ids"] = []string{}
	if agentMode {
		payload["agent_enabled"] = true
	} else {
		payload["agent_enabled"] = false
	}
	patched, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return patched, nil
}

// GetEmbedChannel returns a single embed channel for management, including the
// publish token so admins can copy deploy snippets at any time.
func (h *EmbedChannelHandler) GetEmbedChannel(c *gin.Context) {
	channelID := strings.TrimSpace(c.Param("channel_id"))
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	ch, err := h.embedSvc.GetOwnedChannel(c.Request.Context(), tenantID, channelID)
	if err != nil {
		writeEmbedMgmtError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    embedChannelResponse(ch, ch.PublishToken),
	})
}

// GetEmbedChannelStats returns lightweight usage stats for an embed channel.
func (h *EmbedChannelHandler) GetEmbedChannelStats(c *gin.Context) {
	channelID := strings.TrimSpace(c.Param("channel_id"))
	tenantID := c.GetUint64(types.TenantIDContextKey.String())
	ctx := c.Request.Context()

	if _, err := h.embedSvc.GetOwnedChannel(ctx, tenantID, channelID); err != nil {
		writeEmbedMgmtError(c, err)
		return
	}

	result, err := h.sessionService.CountSessionsBySource(ctx, &types.SessionListQuery{
		TenantID: tenantID,
		Source:   "embed:" + channelID,
		Page:     1,
		PageSize: 1,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	total := result
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"session_count": total,
		},
	})
}

func embedChannelResponse(ch *types.EmbedChannel, publishToken string) gin.H {
	row := gin.H{
		"id":                       ch.ID,
		"tenant_id":                ch.TenantID,
		"agent_id":                 ch.AgentID,
		"name":                     ch.Name,
		"enabled":                  ch.Enabled,
		"allowed_origins":          ch.AllowedOriginsList(),
		"welcome_message":          ch.WelcomeMessage,
		"rate_limit_per_minute":    ch.RateLimitPerMinute,
		"rate_limit_per_day":       ch.RateLimitPerDay,
		"primary_color":            ch.PrimaryColor,
		"page_title":               ch.PageTitle,
		"header_title_mode":        types.NormalizeEmbedHeaderTitleMode(ch.HeaderTitleMode),
		"show_suggested_questions": ch.ShowSuggestedQuestions,
		"widget_position":          ch.WidgetPosition,
		"allow_web_search":         ch.AllowWebSearch,
		"allow_file_upload":        ch.AllowFileUpload,
		"default_locale":           ch.DefaultLocale,
		"webhook_url":              ch.WebhookURL,
		"has_webhook_secret":       ch.WebhookSecret != "",
		"created_at":               ch.CreatedAt,
		"updated_at":               ch.UpdatedAt,
	}
	if publishToken != "" {
		row["publish_token"] = publishToken
	}
	return row
}

func writeEmbedMgmtError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrEmbedChannelNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "embed channel not found"})
	case errors.Is(err, service.ErrEmbedWebhookURLInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	default:
		var appErr *apperrors.AppError
		if errors.As(err, &appErr) && appErr.Code == apperrors.ErrNotFound {
			c.JSON(http.StatusNotFound, gin.H{"error": appErr.Message})
			return
		}
		logger.Error(c.Request.Context(), "embed channel management failed", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "operation failed"})
	}
}
