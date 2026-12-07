package router

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func fullStackInviteTestDB(t *testing.T) (*gorm.DB, bool) {
	t.Helper()
	dsn := os.Getenv("INVITE_FULLSTACK_POSTGRES_DSN")
	if dsn == "" {
		dsn = os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
	}
	if dsn == "" {
		dsn = os.Getenv("SOURCEID_TEST_POSTGRES_DSN")
	}

	var db *gorm.DB
	isPG := dsn != ""
	if isPG {
		admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
		require.NoError(t, err)
		adminSQL, err := admin.DB()
		require.NoError(t, err)
		t.Cleanup(func() { _ = adminSQL.Close() })

		schema := "invite_fs_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
		t.Cleanup(func() { _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE").Error })

		u, err := url.Parse(dsn)
		require.NoError(t, err)
		q := u.Query()
		q.Set("search_path", schema)
		u.RawQuery = q.Encode()

		db, err = gorm.Open(postgres.Open(u.String()), &gorm.Config{Logger: logger.Discard})
		require.NoError(t, err)
	} else {
		var err error
		db, err = gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "invite_fullstack.db")), &gorm.Config{
			Logger: logger.Discard,
		})
		require.NoError(t, err)
	}

	sqlDB, err := db.DB()
	require.NoError(t, err)
	if !isPG {
		sqlDB.SetMaxOpenConns(1)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	require.NoError(t, db.AutoMigrate(
		&types.Tenant{},
		&types.User{},
		&types.AuthToken{},
		&types.TenantMember{},
		&types.TenantInvitation{},
		&types.TenantAPIKey{},
		&types.APIKeyTenantScope{},
		&types.APIKeyKnowledgeBaseScope{},
		&types.AuditLog{},
		&types.SystemSetting{},
		&types.UserNotification{},
		&types.TenantPortalConfig{},
		&types.TenantPortalStage{},
		&types.TenantAccessRequest{},
		&types.KnowledgeBase{},
	))
	require.NoError(t, db.Exec("DROP INDEX IF EXISTS idx_auth_tokens_session_id").Error)
	require.NoError(t, db.Exec("ALTER TABLE auth_tokens DROP COLUMN session_id").Error)

	migDir := "../../migrations/sqlite"
	if isPG {
		migDir = "../../migrations/versioned"
	}
	for _, name := range []string{
		"003024_sourceid_oidc.up.sql",
		"003058_user_enterprise_profiles.up.sql",
	} {
		raw, readErr := os.ReadFile(filepath.Join(migDir, name))
		require.NoError(t, readErr)
		require.NoError(t, db.Exec(string(raw)).Error)
	}
	require.NoError(t, db.Exec("DROP INDEX IF EXISTS idx_tenant_invitations_unique_pending").Error)
	require.NoError(t, db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_tenant_invitations_unique_pending
		ON tenant_invitations(tenant_id, invitee_user_id)
		WHERE status = 'pending' AND deleted_at IS NULL AND invitee_user_id <> ''`).Error)
	return db, isPG
}

func TestTenantInvitationCandidatesFullStackHTTPAndBrowser(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", "invite-candidates-fullstack-secret")
	db, isPG := fullStackInviteTestDB(t)
	ctx := context.Background()

	on := true
	cfg := &config.Config{
		Auth:            &config.AuthConfig{RegistrationMode: "self_serve"},
		FrontendBaseURL: "http://127.0.0.1:18964",
		Tenant:          &config.TenantConfig{EnableRBAC: &on},
	}

	userRepo := repository.NewUserRepository(db)
	candidateRepo, ok := userRepo.(interfaces.InvitationCandidateRepository)
	require.True(t, ok)
	tenantRepo := repository.NewTenantRepository(db)
	memberRepo := repository.NewTenantMemberRepository(db)
	invRepo := repository.NewTenantInvitationRepository(db)
	auditRepo := repository.NewAuditLogRepository(db)
	apiKeyRepo := repository.NewTenantAPIKeyRepository(db)
	tokenRepo := repository.NewAuthTokenRepository(db)
	settingRepo := repository.NewSystemSettingRepository(db)

	auditSvc := service.NewAuditLogService(auditRepo)
	tenants := service.NewTenantService(tenantRepo, nil)
	members := service.NewTenantMemberService(memberRepo, auditSvc, userRepo, tokenRepo)
	users := service.NewUserService(cfg, userRepo, tokenRepo, tenants, members, nil)
	invSvc := service.NewTenantInvitationService(invRepo, members, auditSvc)
	candidateSvc := service.NewInvitationCandidateService(candidateRepo)
	apiKeys := service.NewTenantAPIKeyService(apiKeyRepo)
	settingSvc := service.NewSystemSettingService(settingRepo, auditSvc, nil, cfg)
	portalSvc := service.NewConfiguredPortalService(
		cfg, db, repository.NewPortalRepository(db), tenants, members, nil, auditSvc,
	)
	require.NoError(t, service.ConfigurePortalPublication(portalSvc, service.PortalPolicyAuthorityConfig{
		Enabled:                true,
		AllowSystemAdminReview: true,
		ContractRef:            "ISOLATED_INVITE_ACCEPTANCE",
	}))

	// Create workspaces 1 (requestable portal space) and 99 (cross-tenant check).
	require.NoError(t, db.Create(&types.Tenant{ID: 1, Name: "研发协同空间", Status: "active"}).Error)
	require.NoError(t, db.Create(&types.Tenant{ID: 99, Name: "跨空间测试区", Status: "active"}).Error)
	require.NoError(t, db.Create(&types.TenantPortalConfig{
		TenantID:           1,
		Status:             types.PortalStatusPublished,
		DisplayName:        "研发协同空间",
		AllowAccessRequest: true,
		CreatedBy:          "owner-1",
		UpdatedBy:          "owner-1",
	}).Error)

	password := "Invite-fullstack-2026!"
	hashBytes, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	pwHash := string(hashBytes)

	seedUser := func(id, username, email string, tenantID uint64, active, deleted bool) {
		u := &types.User{
			ID:           id,
			Username:     username,
			Email:        email,
			PasswordHash: pwHash,
			IsActive:     true,
			TenantID:     tenantID,
		}
		require.NoError(t, userRepo.CreateUser(ctx, u))
		if !active {
			require.NoError(t, db.Model(u).Update("is_active", false).Error)
		}
		if deleted {
			require.NoError(t, db.Delete(u).Error)
		}
	}

	seedUser("owner-1", "owner.oa", "owner@corp.test", 1, true, false)
	seedUser("viewer-a", "viewer.oa", "viewer@corp.test", 1, true, false)
	seedUser("cross-owner", "cross.oa", "cross@corp.test", 99, true, false)
	seedUser("u-pending", "zhao.lei", "zhaolei@corp.test", 1, true, false)
	seedUser("u-expired", "qian.jing", "qianjing@corp.test", 1, true, false)
	seedUser("u-disabled", "disabled.oa", "disabled@corp.test", 1, false, false)
	seedUser("u-deleted", "deleted.oa", "deleted@corp.test", 1, true, true)

	now := time.Now().UTC()
	require.NoError(t, db.Create(&types.TenantMember{
		UserID:   "owner-1",
		TenantID: 1,
		Role:     types.TenantRoleOwner,
		Status:   types.TenantMemberStatusActive,
		JoinedAt: now,
	}).Error)
	require.NoError(t, db.Create(&types.TenantMember{
		UserID:   "viewer-a",
		TenantID: 1,
		Role:     types.TenantRoleViewer,
		Status:   types.TenantMemberStatusActive,
		JoinedAt: now,
	}).Error)
	require.NoError(t, db.Create(&types.TenantMember{
		UserID:   "cross-owner",
		TenantID: 99,
		Role:     types.TenantRoleOwner,
		Status:   types.TenantMemberStatusActive,
		JoinedAt: now,
	}).Error)

	// Seed 15 active candidates (>= 2 pages at frontend pageSize=8) + profiles/RJGH.
	type candSeed struct {
		id, username, email, xm, rjxm, empNo, org string
		viaEnrollment                             bool
	}
	named := []candSeed{
		{"u-cand-01", "zhangwei.oa", "zhangwei@corp.test", "张伟", "WeiZhang", "GH0088", "基础架构部", false},
		{"u-cand-02", "limin_oa", "limin@corp.test", "李敏", "MinLi", "GH0099", "数据智能部", true},
		{"u-cand-03", "wangfang_100%", "wangfang@corp.test", "王芳", "FangWang", "GH0103", "平台工程部", false},
	}
	for i := 4; i <= 15; i++ {
		named = append(named, candSeed{
			id:       fmt.Sprintf("u-cand-%02d", i),
			username: fmt.Sprintf("cand%02d.oa", i),
			email:    fmt.Sprintf("cand%02d@corp.test", i),
			xm:       fmt.Sprintf("测试成员%02d", i),
			rjxm:     fmt.Sprintf("Tester%02d", i),
			empNo:    fmt.Sprintf("GH%04d", 200+i),
			org:      "测试中心",
		})
	}
	for _, s := range named {
		seedUser(s.id, s.username, s.email, 99, true, false)
		require.NoError(t, db.Table("user_enterprise_profiles").Create(map[string]any{
			"user_id": s.id, "real_name": s.xm, "xm_name": s.xm, "rj_name": s.rjxm,
			"org_unit_id": "OU-1", "org_unit_code": "C01", "org_unit_name": s.org, "last_synced_at": now,
		}).Error)
		if s.viaEnrollment {
			require.NoError(t, db.Create(&types.SourceIDEnrollment{
				ID: uuid.NewString(), Issuer: "https://sid.corp.test", EmployeeNo: s.empNo,
				UserID: s.id, ReviewedBy: "admin", ReviewReference: "fs-1", CreatedAt: now,
			}).Error)
		} else {
			require.NoError(t, db.Create(&types.ExternalIdentity{
				ID: uuid.NewString(), Provider: "sourceid", Issuer: "https://sid.corp.test",
				Subject: "sub-" + s.id, EmployeeNo: s.empNo, UserID: s.id, LastLoginAt: now,
			}).Error)
		}
	}
	require.NoError(t, db.Table("user_enterprise_profiles").Create(map[string]any{
		"user_id": "u-pending", "real_name": "赵磊", "xm_name": "赵磊", "rj_name": "LeiZhao",
		"org_unit_id": "OU-2", "org_unit_code": "C02", "org_unit_name": "安全部", "last_synced_at": now,
	}).Error)
	require.NoError(t, db.Create(&types.TenantInvitation{
		TenantID: 1, InviteeUserID: "u-pending", Role: types.TenantRoleViewer,
		Status: types.TenantInvitationStatusPending, ExpiresAt: now.Add(48 * time.Hour),
	}).Error)
	require.NoError(t, db.Create(&types.TenantInvitation{
		TenantID: 1, InviteeUserID: "u-expired", Role: types.TenantRoleViewer,
		Status: types.TenantInvitationStatusPending, ExpiresAt: now.Add(-2 * time.Hour),
	}).Error)

	guards := newRBACGuards(cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	engine := gin.New()
	engine.Use(middleware.ErrorHandler())
	engine.Use(middleware.AuditServiceProvider(auditSvc))
	engine.Use(middleware.Auth(tenants, users, members, apiKeys, cfg))
	v1 := engine.Group("/api/v1")
	v1.Use(guards.apiKeyAuthorizer.Middleware())

	invHandler := handler.NewTenantInvitationHandler(invSvc, users, tenants, members, settingSvc, candidateSvc, cfg)
	memberHandler := handler.NewTenantMemberHandler(members, users)
	tenantHandler := handler.NewTenantHandler(tenants, apiKeys, users, members, nil, nil, auditSvc, cfg, nil, nil)
	authHandler := handler.NewAuthHandler(cfg, users, tenants, settingSvc, invSvc)
	auditHandler := handler.NewAuditLogHandler(auditSvc)
	notifHandler := handler.NewNotificationHandler(db)
	portalHandler := handler.NewPortalHandler(portalSvc)

	RegisterAuthRoutes(v1, authHandler, guards)
	RegisterTenantRoutes(v1, tenantHandler, memberHandler, invHandler, auditHandler, guards)
	RegisterMyInvitationRoutes(v1, invHandler)
	RegisterNotificationRoutes(v1, notifHandler)
	RegisterPortalRoutes(v1, portalHandler, guards)
	RegisterSystemAdminRoutes(v1, &handler.SystemHandler{}, nil, guards)

	server := httptest.NewServer(engine)
	defer server.Close()

	httpCall := func(method, path, bearer, apiKey, tenantHeader string, payload any) (int, []byte) {
		var bodyBytes []byte
		if payload != nil {
			var mErr error
			bodyBytes, mErr = json.Marshal(payload)
			require.NoError(t, mErr)
		}
		req, rErr := http.NewRequest(method, server.URL+path, bytes.NewReader(bodyBytes))
		require.NoError(t, rErr)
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
		resp, doErr := http.DefaultClient.Do(req)
		require.NoError(t, doErr)
		defer func() { _ = resp.Body.Close() }()
		var buf bytes.Buffer
		_, rErr = buf.ReadFrom(resp.Body)
		require.NoError(t, rErr)
		return resp.StatusCode, buf.Bytes()
	}
	login := func(email string) string {
		code, body := httpCall(http.MethodPost, "/api/v1/auth/login", "", "", "", map[string]string{
			"email": email, "password": password,
		})
		require.Equal(t, http.StatusOK, code, string(body))
		var resp struct {
			Token string `json:"token"`
		}
		require.NoError(t, json.Unmarshal(body, &resp))
		require.NotEmpty(t, resp.Token)
		return resp.Token
	}

	ownerTok := login("owner@corp.test")
	viewerTok := login("viewer@corp.test")
	crossTok := login("cross@corp.test")

	// Issue Personal MCP key and Tenant API key.
	ownerCtx := context.WithValue(
		context.WithValue(ctx, types.UserIDContextKey, "owner-1"),
		types.TenantIDContextKey, uint64(1),
	)
	mcpKey, err := apiKeys.CreateAPIKey(ownerCtx, interfaces.TenantAPIKeyCreateRequest{
		ScopeType:    types.APIKeyScopeUserMCP,
		OwnerUserID:  "owner-1",
		Name:         "mcp-deny-check",
		ClientType:   types.MCPClientGeneric,
		Capabilities: []string{string(types.APIKeyCapabilityRetrieve)},
		TenantScopes: []types.APIKeyTenantScope{{TenantID: 1, KBScopeMode: types.APIKeyKBScopeAll}},
	})
	require.NoError(t, err)
	tenantKey, err := apiKeys.CreateAPIKey(ownerCtx, interfaces.TenantAPIKeyCreateRequest{
		ScopeType:    types.APIKeyScopeTenant,
		TenantID:     1,
		Name:         "tenant-key-deny-check",
		ClientType:   types.MCPClientGeneric,
		Capabilities: []string{string(types.APIKeyCapabilityManageMembers)},
	})
	require.NoError(t, err)

	// 1. RBAC matrix on real server + DB.
	code, _ := httpCall(http.MethodGet, "/api/v1/tenants/1/invitation-candidates", "", "", "", nil)
	require.Equal(t, http.StatusUnauthorized, code)
	code, _ = httpCall(http.MethodGet, "/api/v1/tenants/1/invitation-candidates", viewerTok, "", "1", nil)
	require.Equal(t, http.StatusForbidden, code)
	code, _ = httpCall(http.MethodGet, "/api/v1/tenants/1/invitation-candidates", crossTok, "", "99", nil)
	require.Equal(t, http.StatusForbidden, code)
	for _, key := range []string{mcpKey.Token, tenantKey.Token} {
		code, _ = httpCall(http.MethodGet, "/api/v1/tenants/1/invitation-candidates", "", key, "1", nil)
		require.Equal(t, http.StatusForbidden, code)
		code, _ = httpCall(http.MethodPost, "/api/v1/tenants/1/invitations/batch", "", key, "1", map[string]any{
			"user_ids": []string{"u-cand-04"}, "role": "viewer",
		})
		require.Equal(t, http.StatusForbidden, code)
	}

	// 2. API default page_size = 20 when omitted, expired invite is NOT pending, and direct reinvite works.
	code, body := httpCall(http.MethodGet, "/api/v1/tenants/1/invitation-candidates", ownerTok, "", "1", nil)
	require.Equal(t, http.StatusOK, code, string(body))
	var candResp struct {
		Data struct {
			Candidates []types.InvitationCandidate `json:"candidates"`
			Total      int64                       `json:"total"`
			PageSize   int                         `json:"page_size"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &candResp))
	require.Equal(t, 20, candResp.Data.PageSize)
	// 15 candidates + u-pending + u-expired + cross-owner (disabled/deleted/members excluded).
	require.EqualValues(t, 18, candResp.Data.Total)
	for _, c := range candResp.Data.Candidates {
		if c.UserID == "u-expired" {
			require.Equal(t, types.InvitationCandidateStatusAvailable, c.Status)
		}
		if c.UserID == "u-pending" {
			require.Equal(t, types.InvitationCandidateStatusPending, c.Status)
		}
	}

	// Legacy email invite + expired re-invite via batch without prior list sweep.
	code, _ = httpCall(http.MethodPost, "/api/v1/tenants/1/invitations", ownerTok, "", "1", map[string]any{
		"email": "cand05@corp.test", "role": "viewer",
	})
	require.Equal(t, http.StatusCreated, code)
	code, body = httpCall(http.MethodPost, "/api/v1/tenants/1/invitations/batch", ownerTok, "", "1", map[string]any{
		"user_ids": []string{"u-expired", "u-pending", "missing-id"}, "role": "contributor",
	})
	require.Equal(t, http.StatusOK, code, string(body))
	var batchResp struct {
		Data struct {
			Summary types.InvitationBatchSummary `json:"summary"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &batchResp))
	require.Equal(t, 1, batchResp.Data.Summary.Succeeded)
	require.Equal(t, 1, batchResp.Data.Summary.Duplicate)
	require.Equal(t, 1, batchResp.Data.Summary.Failed)

	// 3. Auto-accept mode on -> immediate join -> restore off via SystemSettingService.
	_, err = settingSvc.Update(ownerCtx, "tenant.auto_accept_invitation", true)
	require.NoError(t, err)
	code, body = httpCall(http.MethodPost, "/api/v1/tenants/1/invitations/batch", ownerTok, "", "1", map[string]any{
		"user_ids": []string{"u-cand-06"}, "role": "contributor",
	})
	require.Equal(t, http.StatusOK, code, string(body))
	var autoResp struct {
		Data struct {
			AutoAccept bool                         `json:"auto_accept"`
			Summary    types.InvitationBatchSummary `json:"summary"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &autoResp))
	require.True(t, autoResp.Data.AutoAccept)
	require.Equal(t, 1, autoResp.Data.Summary.Succeeded)
	// Restore auto_accept_invitation = false for interactive browser invitation acceptance flow.
	_, err = settingSvc.Update(ownerCtx, "tenant.auto_accept_invitation", false)
	require.NoError(t, err)

	// Portal access request + share link regression (cross-owner in tenant 99 requests access to tenant 1).
	code, body = httpCall(
		http.MethodPost,
		"/api/v1/portal/spaces/1/access-requests",
		crossTok,
		"",
		"99",
		map[string]any{"reason": "Need read access for integration check"},
	)
	require.Equal(t, http.StatusCreated, code, string(body))
	code, _ = httpCall(http.MethodGet, "/api/v1/tenants/1/access-requests", ownerTok, "", "1", nil)
	require.Equal(t, http.StatusOK, code)

	t.Logf("FULLSTACK_HTTP_RBAC_PASS pg=%v", isPG)

	if os.Getenv("INVITE_BROWSER_E2E") != "1" {
		return
	}

	bCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(bCtx, "node", "tests/tenant-members/browser.mjs")
	cmd.Dir = "../../frontend"
	cmd.Env = append(
		os.Environ(),
		"INVITE_BACKEND="+server.URL,
		"INVITE_PASSWORD="+password,
		fmt.Sprintf("INVITE_PG=%v", isPG),
	)
	out, runErr := cmd.CombinedOutput()
	require.NoError(t, runErr, string(out))
	t.Log(string(out))
}
