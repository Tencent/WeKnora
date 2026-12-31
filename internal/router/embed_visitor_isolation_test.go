package router

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/handler"
	sessionhandler "github.com/Tencent/WeKnora/internal/handler/session"
	"github.com/Tencent/WeKnora/internal/mcp"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/storageurl"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type e2eEmbedAgentService struct {
	interfaces.CustomAgentService
	agent *types.CustomAgent
}

func (s e2eEmbedAgentService) GetAgentByID(_ context.Context, id string) (*types.CustomAgent, error) {
	if s.agent != nil && s.agent.ID == id {
		return s.agent, nil
	}
	return nil, nil
}

type e2eEmbedTenantService struct {
	interfaces.TenantService
	tenant *types.Tenant
}

func (s e2eEmbedTenantService) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	if s.tenant != nil && s.tenant.ID == id {
		return s.tenant, nil
	}
	return nil, nil
}

func setupEmbedVisitorE2E(t *testing.T) (
	engine *gin.Engine,
	db *gorm.DB,
	mr *miniredis.Miniredis,
	ch *types.EmbedChannel,
	oauthRepo interfaces.MCPOAuthRepository,
	mcpServiceID string,
) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	t.Setenv("SYSTEM_SIGNING_KEY", "test-embed-visitor-e2e-signing-key-32b")
	t.Setenv("SYSTEM_AES_KEY", "test-embed-visitor-aes-key-32b!!")

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "embed-visitor.sqlite")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(
		&types.EmbedChannel{},
		&types.Session{},
		&types.Message{},
		&types.MessageArtifactRecord{},
		&types.MCPService{},
		&types.MCPOAuthToken{},
		&types.AgentPrompt{},
	))
	require.NoError(t, db.Exec(`CREATE TABLE im_channel_sessions (
		id TEXT PRIMARY KEY,
		platform TEXT NOT NULL,
		user_id TEXT NOT NULL,
		chat_id TEXT NOT NULL DEFAULT '',
		thread_id TEXT NOT NULL DEFAULT '',
		session_id TEXT NOT NULL,
		tenant_id INTEGER NOT NULL,
		agent_id TEXT DEFAULT '',
		im_channel_id TEXT DEFAULT '',
		status TEXT NOT NULL DEFAULT 'active',
		metadata TEXT DEFAULT '{}',
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error)

	mr = miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	const (
		tenantID   = uint64(42)
		agentID    = "agent-order-bot"
		publishTok = "em_order_portal_publish_token"
		origin     = "https://orders.example.com"
	)
	mcpServiceID = "mcp-orders-oauth"

	ch = &types.EmbedChannel{
		// Process-wide rate limiters use the channel ID as part of their key.
		ID:                 uuid.NewString(),
		TenantID:           tenantID,
		AgentID:            agentID,
		Name:               "Order Portal",
		Enabled:            true,
		PublishToken:       publishTok,
		AllowedOrigins:     types.JSON(`["` + origin + `"]`),
		RateLimitPerMinute: 120,
		RateLimitPerDay:    10000,
	}
	require.NoError(t, db.Create(ch).Error)

	mcpURL := "https://mcp.orders.example.com/sse"
	require.NoError(t, db.Create(&types.MCPService{
		ID:            mcpServiceID,
		TenantID:      tenantID,
		Name:          "Orders MCP",
		Enabled:       true,
		TransportType: types.MCPTransportSSE,
		URL:           &mcpURL,
		AuthConfig: &types.MCPAuthConfig{
			AuthType: types.MCPAuthOAuth,
		},
	}).Error)

	embedRepo := repository.NewEmbedChannelRepository(db)
	sessionRepo := repository.NewSessionRepository(db)
	messageRepo := repository.NewMessageRepository(db)
	oauthRepo = repository.NewMCPOAuthRepository(db)
	mcpServiceRepo := repository.NewMCPServiceRepository(db)

	agentSvc := e2eEmbedAgentService{agent: &types.CustomAgent{
		ID:       agentID,
		TenantID: tenantID,
		Name:     "Order Assistant",
		// The channel's agent must be able to use the service; the embed
		// OAuth endpoints scope every call to the agent's MCP selection.
		Config: types.CustomAgentConfig{
			MCPSelectionMode: "selected",
			MCPServices:      []string{mcpServiceID},
		},
	}}
	tenantSvc := e2eEmbedTenantService{tenant: &types.Tenant{ID: tenantID}}

	embedSvc := service.NewEmbedChannelService(embedRepo, agentSvc, nil, nil, rdb)
	webSearchStateSvc := service.NewWebSearchStateService(rdb, nil, nil)
	sessionSvc := service.NewSessionService(
		nil, sessionRepo, messageRepo, nil, nil, nil, nil, tenantSvc,
		nil, nil, webSearchStateSvc, nil, nil, nil, nil, nil, nil, nil,
		service.HostSandboxManager{}, nil, nil, nil, nil, nil,
	)
	messageSvc := service.NewMessageService(messageRepo, sessionRepo, tenantSvc, nil, nil, nil, nil, nil)
	mcpSvc := service.NewMCPServiceService(mcpServiceRepo, nil, oauthRepo)
	oauthMgr := mcp.NewOAuthManager(oauthRepo, mcpServiceRepo, rdb)

	sessionH := sessionhandler.NewHandler(sessionSvc,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	messageH := handler.NewMessageHandler(messageSvc, nil, nil, nil, storageurl.RequestAccess{})
	oauthH := handler.NewMCPOAuthHandler(oauthMgr, nil, mcpSvc, nil, nil)
	embedH := handler.NewEmbedChannelHandler(embedSvc, sessionSvc, sessionH, messageH, nil, oauthH, nil, rdb)

	engine = gin.New()
	engine.Use(middleware.ErrorHandler())
	RegisterEmbedPublicRoutes(engine, embedH, embedSvc, tenantSvc, rdb, nil, nil)
	return engine, db, mr, ch, oauthRepo, mcpServiceID
}

// TestEmbedHostBoundVisitorIsolationAndRecovery exercises the full HTTP stack
// (router -> EmbedAuth -> EmbedChannelHandler -> EmbedChannelService/Redis ->
// SessionService/MessageService/MCPOAuthHandler -> SQLite) for issue #6094:
//   - User A and User B on the same browser cannot see each other's sessions or
//     reuse each other's MCP OAuth tokens, even when presenting stale handles or
//     spoofed X-Embed-Visitor headers.
//   - Anonymous tokens cannot enumerate or access host-bound sessions, while
//     existing anonymous embed flows keep working unchanged.
//   - When User A signs back in (or uses a fresh browser), GET /sessions returns
//     freshly signed handles and full conversation/OAuth continuity.
func TestEmbedHostBoundVisitorIsolationAndRecovery(t *testing.T) {
	r, db, mr, ch, oauthRepo, mcpServiceID := setupEmbedVisitorE2E(t)
	const origin = "https://orders.example.com"

	doReq := func(method, path, token, sig, visitorHeader, body string) *httptest.ResponseRecorder {
		var reader *bytes.Reader
		if body != "" {
			reader = bytes.NewReader([]byte(body))
		} else {
			reader = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "/api/v1/embed/"+ch.ID+path, reader)
		req.Header.Set("Origin", origin)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Embed "+token)
		}
		if sig != "" {
			req.Header.Set("X-Embed-Session", sig)
		}
		if visitorHeader != "" {
			req.Header.Set(types.EmbedVisitorHeader, visitorHeader)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// Seed a legacy ownerless session in the same channel and a session in
	// another channel to confirm strict scoping never leaks either row.
	require.NoError(t, db.Create(&types.Session{
		ID:          "legacy-ownerless-session",
		TenantID:    ch.TenantID,
		UserID:      "",
		Title:       "Legacy",
		Description: service.EmbedSessionDescription(ch.ID),
	}).Error)
	require.NoError(t, db.Create(&types.Session{
		ID:          "other-channel-session",
		TenantID:    ch.TenantID,
		UserID:      types.EmbedUserPrincipal(ch.TenantID, "other-channel", "customer-a").StorageID(),
		Title:       "Other Channel",
		Description: service.EmbedSessionDescription("other-channel"),
	}).Error)

	// 1. Exchange validation checks: conflict, invalid chars, malformed JSON, session-token rejection.
	w := doReq(http.MethodPost, "/exchange", ch.PublishToken, "", "customer-b", `{"visitor_id":"customer-a"}`)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	w = doReq(http.MethodPost, "/exchange", ch.PublishToken, "", "", `{"visitor_id":"bad\nid"}`)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	w = doReq(http.MethodPost, "/exchange", ch.PublishToken, "", "", `{"visitor_id":"`+strings.Repeat("x", 129)+`"}`)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	w = doReq(http.MethodPost, "/exchange", ch.PublishToken, "", "", `{not-json`)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	// 2. Host backend exchanges publish token for User A via JSON body.
	w = doReq(http.MethodPost, "/exchange", ch.PublishToken, "", "", `{"visitor_id":"customer-a"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var exchangeA struct {
		Success bool `json:"success"`
		Data    struct {
			SessionToken string `json:"session_token"`
			ExpiresIn    int    `json:"expires_in"`
			VisitorID    string `json:"visitor_id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &exchangeA))
	require.True(t, exchangeA.Success)
	require.True(t, strings.HasPrefix(exchangeA.Data.SessionToken, "ems_"))
	require.Equal(t, "customer-a", exchangeA.Data.VisitorID)
	tokenA := exchangeA.Data.SessionToken

	// A session token cannot re-exchange for another visitor.
	w = doReq(http.MethodPost, "/exchange", tokenA, "", "", `{"visitor_id":"customer-b"}`)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

	// 3. GET /config exposes the server-bound visitor_id for User A.
	w = doReq(http.MethodGet, "/config", tokenA, "", "", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var cfgA struct {
		Data types.EmbedChannelPublicConfig `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &cfgA))
	require.Equal(t, "customer-a", cfgA.Data.VisitorID)

	// 4. User A creates a session and writes messages; owner is embed_visitor principal.
	w = doReq(http.MethodPost, "/sessions", tokenA, "", "", "")
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var createdA struct {
		Data struct {
			ID  string `json:"id"`
			Sig string `json:"sig"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &createdA))
	sessionA, sigA := createdA.Data.ID, createdA.Data.Sig
	require.NotEmpty(t, sessionA)
	require.NotEmpty(t, sigA)

	var storedSessionA types.Session
	require.NoError(t, db.Where("id = ?", sessionA).First(&storedSessionA).Error)
	principalA := types.EmbedUserPrincipal(ch.TenantID, ch.ID, "customer-a")
	require.Equal(t, principalA.StorageID(), storedSessionA.UserID)
	require.Equal(t, types.AuthSourceEmbed, storedSessionA.OwnerAuthSource)

	require.NoError(t, db.Model(&types.Session{}).Where("id = ?", sessionA).Update("title", "Customer A Orders").Error)
	require.NoError(t, db.Create(&types.Message{
		ID:          "msg-a-1",
		SessionID:   sessionA,
		Role:        "user",
		Content:     "Check my order #A-1001",
		IsCompleted: true,
		CreatedAt:   time.Now().Add(-time.Minute),
	}).Error)

	// 4b. An MCP service outside the channel agent's selection must not be
	// addressable through the embed OAuth surface, even when it belongs to the
	// same workspace.
	w = doReq(http.MethodGet, "/sessions/"+sessionA+"/mcp-services/other-agent-service/oauth/status",
		tokenA, sigA, "", "")
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	w = doReq(http.MethodPost, "/sessions/"+sessionA+"/mcp-services/other-agent-service/oauth/authorize-url",
		tokenA, sigA, "", "{\"redirect_uri\":\"https://orders.example.com/api/v1/mcp-oauth/callback\"}")
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())

	// 4c. The channel-scoped service still cannot register a redirect hosted
	// outside this deployment: the registration is shared by every later
	// authorization of the service.
	w = doReq(http.MethodPost, "/sessions/"+sessionA+"/mcp-services/"+mcpServiceID+"/oauth/authorize-url",
		tokenA, sigA, "", "{\"redirect_uri\":\"https://evil.example.net/api/v1/mcp-oauth/callback\"}")
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())

	// 5. Persist an OAuth token for User A under embed_visitor principal.
	require.NoError(t, oauthRepo.SaveTokenForPrincipal(context.Background(), &types.MCPOAuthToken{
		TenantID:      ch.TenantID,
		UserID:        principalA.StorageID(),
		PrincipalType: principalA.Type,
		PrincipalID:   principalA.ID,
		ServiceID:     mcpServiceID,
		AccessToken:   "oauth-access-customer-a",
		TokenType:     "Bearer",
		ExpiresAt:     time.Now().Add(time.Hour),
	}))

	// User A sees authorized=true even if a stale/spoofed X-Embed-Visitor header is sent.
	w = doReq(http.MethodGet, "/sessions/"+sessionA+"/mcp-services/"+mcpServiceID+"/oauth/status",
		tokenA, sigA, "customer-b", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var oauthStatus struct {
		Data struct {
			Authorized bool `json:"authorized"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &oauthStatus))
	require.True(t, oauthStatus.Data.Authorized, "User A must resolve under bound principal A")

	// 6. User B logs in on the same browser; host exchanges via X-Embed-Visitor header.
	w = doReq(http.MethodPost, "/exchange", ch.PublishToken, "", "customer-b", "{}")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var exchangeB struct {
		Data struct {
			SessionToken string `json:"session_token"`
			VisitorID    string `json:"visitor_id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &exchangeB))
	require.Equal(t, "customer-b", exchangeB.Data.VisitorID)
	tokenB := exchangeB.Data.SessionToken

	// User B's GET /sessions must be completely empty (no User A, no ownerless, no other-channel rows).
	w = doReq(http.MethodGet, "/sessions", tokenB, "", "", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var listB struct {
		Data struct {
			Sessions []map[string]any `json:"sessions"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listB))
	require.Empty(t, listB.Data.Sessions)

	// User B cannot read, delete, or query OAuth on User A's session even with
	// A's cached handle from localStorage and a spoofed X-Embed-Visitor header.
	w = doReq(http.MethodGet, "/messages/"+sessionA+"/load?limit=20", tokenB, sigA, "customer-a", "")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

	w = doReq(http.MethodDelete, "/sessions/"+sessionA, tokenB, sigA, "customer-a", "")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

	w = doReq(http.MethodGet, "/sessions/"+sessionA+"/mcp-services/"+mcpServiceID+"/oauth/status",
		tokenB, sigA, "customer-a", "")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

	// User B creates their own session and checks MCP OAuth: MUST be unauthorized
	// even if User B spoofs X-Embed-Visitor: customer-a.
	w = doReq(http.MethodPost, "/sessions", tokenB, "", "", "")
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var createdB struct {
		Data struct {
			ID  string `json:"id"`
			Sig string `json:"sig"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &createdB))
	sessionB, sigB := createdB.Data.ID, createdB.Data.Sig

	w = doReq(http.MethodGet, "/sessions/"+sessionB+"/mcp-services/"+mcpServiceID+"/oauth/status",
		tokenB, sigB, "customer-a", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	oauthStatus.Data.Authorized = true
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &oauthStatus))
	require.False(t, oauthStatus.Data.Authorized, "User B must NOT inherit User A's OAuth token")

	// 7. Anonymous/unbound tokens stay isolated from bound sessions and keep working normally.
	w = doReq(http.MethodPost, "/exchange", ch.PublishToken, "", "", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var exchangeAnon struct {
		Data struct {
			SessionToken string `json:"session_token"`
			VisitorID    string `json:"visitor_id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &exchangeAnon))
	require.Empty(t, exchangeAnon.Data.VisitorID)
	tokenAnon := exchangeAnon.Data.SessionToken

	// GET /config for anonymous omits visitor_id; GET /sessions is forbidden.
	w = doReq(http.MethodGet, "/config", tokenAnon, "", "", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NotContains(t, w.Body.String(), `"visitor_id"`)

	w = doReq(http.MethodGet, "/sessions", tokenAnon, "", "", "")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

	// Anonymous token cannot access User A's session even with sigA or v2 signature.
	w = doReq(http.MethodGet, "/messages/"+sessionA+"/load?limit=20", tokenAnon, sigA, "customer-a", "")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	legacySigForA := service.SignEmbedSessionHandle(ch, sessionA)
	w = doReq(http.MethodGet, "/messages/"+sessionA+"/load?limit=20", tokenAnon, legacySigForA, "customer-a", "")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

	// Anonymous session creation, load, and cross-isolation from bound visitors work normally.
	w = doReq(http.MethodPost, "/sessions", tokenAnon, "", "", "")
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var createdAnon struct {
		Data struct {
			ID  string `json:"id"`
			Sig string `json:"sig"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &createdAnon))
	w = doReq(http.MethodGet, "/messages/"+createdAnon.Data.ID+"/load?limit=20",
		tokenAnon, createdAnon.Data.Sig, "", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	// Bound visitor A cannot access anonymous session either.
	w = doReq(http.MethodGet, "/messages/"+createdAnon.Data.ID+"/load?limit=20", tokenA, createdAnon.Data.Sig, "", "")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())

	// CRITICAL namespace isolation: an anonymous caller on their OWN valid
	// anonymous session who spoofs X-Embed-Visitor: customer-a resolves to
	// PrincipalEmbedVisitor (embed_visitor), NEVER PrincipalEmbedUser (embed_user),
	// so they MUST NOT access User A's MCP OAuth token.
	w = doReq(http.MethodGet,
		"/sessions/"+createdAnon.Data.ID+"/mcp-services/"+mcpServiceID+"/oauth/status",
		tokenAnon, createdAnon.Data.Sig, "customer-a", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	oauthStatus.Data.Authorized = true
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &oauthStatus))
	require.False(t, oauthStatus.Data.Authorized,
		"anonymous X-Embed-Visitor must NOT collide with host-bound embed_user OAuth token")

	// Webhook relay rejects body session_id spoofing (mismatched path vs body).
	w = doReq(http.MethodPost, "/sessions/"+sessionB+"/events", tokenB, sigB, "",
		`{"type":"message_sent","session_id":"`+sessionA+`","query":"spoofed"}`)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	w = doReq(http.MethodPost, "/sessions/"+sessionB+"/events", tokenB, sigB, "",
		`{"type":"message_sent","query":"valid"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	// 8. User A logs back in on a fresh browser (new ems_ token, zero localStorage):
	//    GET /sessions recovers User A's history with freshly signed handle, messages, and OAuth.
	w = doReq(http.MethodPost, "/exchange", ch.PublishToken, "", "", `{"visitor_id":"customer-a"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &exchangeA))
	tokenA2 := exchangeA.Data.SessionToken

	w = doReq(http.MethodGet, "/sessions?limit=30", tokenA2, "", "", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var listA struct {
		Success bool `json:"success"`
		Data    struct {
			Sessions []struct {
				ID          string `json:"id"`
				Sig         string `json:"sig"`
				Title       string `json:"title"`
				HasMessages bool   `json:"has_messages"`
			} `json:"sessions"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listA))
	require.True(t, listA.Success)
	require.Len(t, listA.Data.Sessions, 1)
	require.Equal(t, sessionA, listA.Data.Sessions[0].ID)
	require.Equal(t, "Customer A Orders", listA.Data.Sessions[0].Title)
	require.True(t, listA.Data.Sessions[0].HasMessages)
	recoveredSigA := listA.Data.Sessions[0].Sig
	require.NotEmpty(t, recoveredSigA)

	// Load full messages with the recovered handle.
	w = doReq(http.MethodGet, "/messages/"+sessionA+"/load?limit=20", tokenA2, recoveredSigA, "", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "Check my order #A-1001")

	// OAuth authorization is still active for User A after re-login.
	w = doReq(http.MethodGet, "/sessions/"+sessionA+"/mcp-services/"+mcpServiceID+"/oauth/status",
		tokenA2, recoveredSigA, "", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	oauthStatus.Data.Authorized = false
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &oauthStatus))
	require.True(t, oauthStatus.Data.Authorized)

	// User A can delete their own bound session; afterwards GET /sessions is empty.
	w = doReq(http.MethodDelete, "/sessions/"+sessionA, tokenA2, recoveredSigA, "", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	w = doReq(http.MethodGet, "/sessions", tokenA2, "", "", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listA))
	require.Empty(t, listA.Data.Sessions)

	// 9. Unsigned legacy cache entries cannot authorize a request.
	require.NoError(t, mr.Set("embed:session:ems_legacy_plain_token", ch.ID))
	w = doReq(http.MethodGet, "/config", "ems_legacy_plain_token", "", "", "")
	require.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())

	// 10. Non-ASCII (Unicode) visitor_id works end-to-end without X-Embed-Visitor header.
	w = doReq(http.MethodPost, "/exchange", ch.PublishToken, "", "", `{"visitor_id":"客户-a"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var exchangeUni struct {
		Data struct {
			SessionToken string `json:"session_token"`
			VisitorID    string `json:"visitor_id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &exchangeUni))
	require.Equal(t, "客户-a", exchangeUni.Data.VisitorID)
	w = doReq(http.MethodPost, "/sessions", exchangeUni.Data.SessionToken, "", "", "")
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	w = doReq(http.MethodGet, "/sessions", exchangeUni.Data.SessionToken, "", "", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listA))
	require.Len(t, listA.Data.Sessions, 1)

	// 11. Long UUID embed_user storage IDs (>64 chars) persist cleanly in AgentPrompt.
	longOwner := types.EmbedUserPrincipal(
		ch.TenantID,
		"11111111-2222-3333-4444-555555555555",
		"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
	).StorageID()
	require.Greater(t, len(longOwner), 64)
	exp := time.Now().Add(time.Hour)
	prompt := &types.AgentPrompt{
		ID:                 "prompt-embed-user-long",
		Kind:               types.AgentPromptKindMCPOAuth,
		Status:             types.AgentPromptPending,
		TenantID:           ch.TenantID,
		UserID:             longOwner,
		ResolvedBy:         longOwner,
		SessionID:          sessionB,
		AssistantMessageID: "msg-b-1",
		Request:            types.JSON(`{}`),
		ExpiresAt:          &exp,
	}
	require.NoError(t, db.Create(prompt).Error)
	var loadedPrompt types.AgentPrompt
	require.NoError(t, db.Where("id = ?", prompt.ID).First(&loadedPrompt).Error)
	require.Equal(t, longOwner, loadedPrompt.UserID)
	require.Equal(t, longOwner, loadedPrompt.ResolvedBy)
}
