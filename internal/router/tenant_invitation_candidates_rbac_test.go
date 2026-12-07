package router

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestInvitationCandidatesAndBatchInvite_RBACAndEndToEndHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	f := fixture.New(t)

	// Promote 'owner' to owner of tenant 1, and 'A' remains viewer in tenant 1.
	require.NoError(t, f.DB.Exec(
		"UPDATE tenant_members SET role = 'owner' WHERE user_id = 'owner' AND tenant_id = 1",
	).Error)
	// Give 'B' owner role in tenant 99 to test cross-tenant rejection against /tenants/1/*.
	require.NoError(t, f.DB.Exec(
		"UPDATE tenant_members SET role = 'owner' WHERE user_id = 'B' AND tenant_id = 99",
	).Error)

	on := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &on}}

	userRepo := repository.NewUserRepository(f.DB)
	candidateRepo, ok := userRepo.(interfaces.InvitationCandidateRepository)
	require.True(t, ok)

	tenants := documentTestTenants{repo: repository.NewTenantRepository(f.DB)}
	members := portalM7Members{documentTestMembers{repo: repository.NewTenantMemberRepository(f.DB)}}
	users := service.NewUserService(
		cfg, userRepo, repository.NewAuthTokenRepository(f.DB), tenants, members, nil,
	)
	apiKeys := service.NewTenantAPIKeyService(repository.NewTenantAPIKeyRepository(f.DB))
	auditRepo := repository.NewAuditLogRepository(f.DB)
	auditSvc := service.NewAuditLogService(auditRepo)
	memberSvc := service.NewTenantMemberService(
		repository.NewTenantMemberRepository(f.DB),
		auditSvc,
		userRepo,
		repository.NewAuthTokenRepository(f.DB),
	)
	invSvc := service.NewTenantInvitationService(repository.NewTenantInvitationRepository(f.DB), memberSvc, auditSvc)
	candidateSvc := service.NewInvitationCandidateService(candidateRepo)

	invHandler := handler.NewTenantInvitationHandler(invSvc, users, tenants, memberSvc, nil, candidateSvc, cfg)
	memberHandler := handler.NewTenantMemberHandler(memberSvc, users)
	tenantHandler := handler.NewTenantHandler(tenants, apiKeys, users, memberSvc, nil, nil, auditSvc, cfg, nil, nil)
	guards := newRBACGuards(cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	engine := gin.New()
	engine.Use(middleware.ErrorHandler())
	engine.Use(middleware.Auth(tenants, users, members, apiKeys, cfg), guards.apiKeyAuthorizer.Middleware())
	v1 := engine.Group("/api/v1")
	RegisterTenantRoutes(v1, tenantHandler, memberHandler, invHandler, nil, guards)
	RegisterSystemAdminRoutes(v1, &handler.SystemHandler{}, nil, guards)

	tokens := map[string]string{}
	for _, id := range []string{"owner", "A", "B"} {
		u, err := userRepo.GetUserByID(context.Background(), id)
		require.NoError(t, err)
		tok, _, err := users.GenerateTokens(context.Background(), u)
		require.NoError(t, err)
		tokens[id] = tok
	}

	// Issue both a Personal MCP Key and a Tenant API Key (with manage_members)
	// to verify neither API-key principal can browse candidate users or batch-invite.
	mcpCreated, err := apiKeys.CreateAPIKey(
		fixture.Web("owner", 1),
		interfaces.TenantAPIKeyCreateRequest{
			ScopeType:    types.APIKeyScopeUserMCP,
			OwnerUserID:  "owner",
			Name:         "owner-mcp-key",
			ClientType:   types.MCPClientGeneric,
			Capabilities: []string{string(types.APIKeyCapabilityRetrieve)},
			TenantScopes: []types.APIKeyTenantScope{{TenantID: 1, KBScopeMode: types.APIKeyKBScopeAll}},
		},
	)
	require.NoError(t, err)
	rawMCPToken := mcpCreated.Token
	tenantKeyCreated, err := apiKeys.CreateAPIKey(
		fixture.Web("owner", 1),
		interfaces.TenantAPIKeyCreateRequest{
			ScopeType:    types.APIKeyScopeTenant,
			TenantID:     1,
			Name:         "tenant-manage-members-key",
			ClientType:   types.MCPClientGeneric,
			Capabilities: []string{string(types.APIKeyCapabilityManageMembers)},
		},
	)
	require.NoError(t, err)
	rawTenantKey := tenantKeyCreated.Token

	doReq := func(method, path, bearer, apiKey string, tenantHeader string, body any) *httptest.ResponseRecorder {
		var rBody *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rBody = bytes.NewReader(raw)
		} else {
			rBody = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rBody)
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if apiKey != "" {
			req.Header.Set("X-API-Key", apiKey)
		}
		if tenantHeader != "" {
			req.Header.Set("X-Tenant-ID", tenantHeader)
		}
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w
	}

	// 1. Unauthenticated -> 401
	w := doReq(http.MethodGet, "/api/v1/tenants/1/invitation-candidates", "", "", "", nil)
	require.Equal(t, http.StatusUnauthorized, w.Code)

	// 2. Non-owner member (A = viewer) -> 403
	w = doReq(http.MethodGet, "/api/v1/tenants/1/invitation-candidates", tokens["A"], "", "1", nil)
	require.Equal(t, http.StatusForbidden, w.Code)
	w = doReq(http.MethodPost, "/api/v1/tenants/1/invitations/batch", tokens["A"], "", "1", map[string]any{
		"user_ids": []string{"C"}, "role": "viewer",
	})
	require.Equal(t, http.StatusForbidden, w.Code)

	// 3. Cross-tenant owner (B = owner of tenant 99 hitting /tenants/1/*) -> 403
	w = doReq(http.MethodGet, "/api/v1/tenants/1/invitation-candidates", tokens["B"], "", "99", nil)
	require.Equal(t, http.StatusForbidden, w.Code)
	w = doReq(http.MethodPost, "/api/v1/tenants/1/invitations/batch", tokens["B"], "", "99", map[string]any{
		"user_ids": []string{"C"}, "role": "viewer",
	})
	require.Equal(t, http.StatusForbidden, w.Code)

	// 4. Personal MCP Key and Tenant API Key -> 403 on both new routes
	for _, apiTok := range []string{rawMCPToken, rawTenantKey} {
		w = doReq(http.MethodGet, "/api/v1/tenants/1/invitation-candidates", "", apiTok, "1", nil)
		require.Equal(t, http.StatusForbidden, w.Code)
		w = doReq(http.MethodPost, "/api/v1/tenants/1/invitations/batch", "", apiTok, "1", map[string]any{
			"user_ids": []string{"C"}, "role": "viewer",
		})
		require.Equal(t, http.StatusForbidden, w.Code)
	}

	// 5. System admin user endpoint still forbids tenant Owner
	w = doReq(http.MethodGet, "/api/v1/system/admin/users", tokens["owner"], "", "1", nil)
	require.Equal(t, http.StatusForbidden, w.Code)

	// 6. Tenant Owner lists candidates (B, C, D are not in tenant 1) and batch-invites C & D
	w = doReq(http.MethodGet, "/api/v1/tenants/1/invitation-candidates", tokens["owner"], "", "1", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var candResp struct {
		Success bool `json:"success"`
		Data    struct {
			Candidates []types.InvitationCandidate `json:"candidates"`
			Total      int64                       `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &candResp))
	require.EqualValues(t, 3, candResp.Data.Total)

	w = doReq(http.MethodPost, "/api/v1/tenants/1/invitations/batch", tokens["owner"], "", "1", map[string]any{
		"user_ids": []string{"C", "D"}, "role": "contributor",
	})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var batchResp struct {
		Data struct {
			Results []types.InvitationBatchResult `json:"results"`
			Summary types.InvitationBatchSummary  `json:"summary"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &batchResp))
	require.Equal(t, 2, batchResp.Data.Summary.Succeeded)

	// Re-listing candidates now marks C and D as status="pending"
	w = doReq(http.MethodGet, "/api/v1/tenants/1/invitation-candidates?q=C", tokens["owner"], "", "1", nil)
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &candResp))
	require.Len(t, candResp.Data.Candidates, 1)
	require.Equal(t, types.InvitationCandidateStatusPending, candResp.Data.Candidates[0].Status)

	// Audit log contains rbac.invitation_sent entries emitted via existing invitation service
	logs, err := auditRepo.List(context.Background(), 1, &interfaces.AuditLogQuery{
		Action: types.AuditActionInvitationSent,
		Limit:  20,
	})
	require.NoError(t, err)
	require.Len(t, logs, 2)

	// Existing share-link route still works for Owner
	w = doReq(http.MethodPost, "/api/v1/tenants/1/invite-links", tokens["owner"], "", "1", map[string]any{
		"role": "viewer",
	})
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
}
