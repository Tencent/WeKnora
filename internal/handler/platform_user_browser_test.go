package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type platformBrowserTenants struct {
	interfaces.TenantService
	db *gorm.DB
}

func (s platformBrowserTenants) GetTenantByID(ctx context.Context, id uint64) (*types.Tenant, error) {
	var tenant types.Tenant
	err := s.db.WithContext(ctx).First(&tenant, id).Error
	return &tenant, err
}

func (s platformBrowserTenants) GetTenantsByIDs(ctx context.Context, ids []uint64) (map[uint64]*types.Tenant, error) {
	out := map[uint64]*types.Tenant{}
	for _, id := range ids {
		tenant, err := s.GetTenantByID(ctx, id)
		if err != nil {
			return nil, err
		}
		out[id] = tenant
	}
	return out, nil
}

// This uses the real login, token service, live Auth and SystemAdmin middleware,
// handlers and repositories. Every account and workspace is an isolated fixture.
func TestPlatformUserConsoleHTTPAndBrowser(t *testing.T) {
	t.Setenv("JWT_SECRET", "platform-users-isolated-test-secret-only")
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "console.db")), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(
		t,
		db.AutoMigrate(
			&types.Tenant{},
			&types.User{},
			&types.AuthToken{},
			&types.TenantMember{},
			&types.ExternalIdentity{},
			&types.SourceIDEnrollment{},
			&types.TenantAPIKey{},
			&types.AuditLog{},
			&types.UserEnterpriseProfile{},
		),
	)
	require.NoError(t, db.Create(&types.Tenant{ID: 42, Name: "Fixture workspace", Status: "active"}).Error)
	users := repository.NewUserRepository(db)
	password := "Platform-fixture-only-2026!"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	for i := 0; i < 28; i++ {
		id := fmt.Sprintf("employee-%02d", i)
		require.NoError(
			t,
			users.CreateUser(
				context.Background(),
				&types.User{
					ID:           id,
					Username:     id,
					Email:        id + "@example.test",
					PasswordHash: string(hash),
					IsActive:     true,
				},
			),
		)
	}
	require.NoError(
		t,
		users.CreateUser(
			context.Background(),
			&types.User{
				ID:            "platform-admin",
				Username:      "platform-admin",
				Email:         "admin@example.test",
				PasswordHash:  string(hash),
				IsActive:      true,
				IsSystemAdmin: true,
			},
		),
	)
	require.NoError(
		t,
		users.CreateUser(
			context.Background(),
			&types.User{
				ID:           "space-admin",
				Username:     "space-admin",
				Email:        "space-admin@example.test",
				PasswordHash: string(hash),
				IsActive:     true,
				TenantID:     42,
			},
		),
	)
	require.NoError(
		t,
		db.Create(
			&types.TenantMember{
				UserID:   "space-admin",
				TenantID: 42,
				Role:     types.TenantRoleAdmin,
				Status:   types.TenantMemberStatusActive,
			},
		).
			Error,
	)
	require.NoError(
		t,
		db.Create(
			&types.ExternalIdentity{
				ID:         "employee-binding",
				Provider:   "sourceid",
				Issuer:     "https://sid-fixture.invalid",
				Subject:    "sub-26",
				EmployeeNo: "EMP-26",
				UserID:     "employee-26",
			},
		).
			Error,
	)
	require.NoError(t, db.Create(&types.UserEnterpriseProfile{
		UserID: "employee-26", RealName: "张三", XMName: "张三", RJName: "张三1",
		OrgUnitID: "raw-unit-A", OrgUnitCode: "001-A", PositionCode: "P-01",
		LastSyncedAt: time.Now().UTC(),
	}).Error)
	enabled := true
	cfg := &config.Config{
		Auth: &config.AuthConfig{
			RegistrationMode:  config.AuthRegistrationModeInviteOnly,
			DefaultTenantMode: config.AuthDefaultTenantModeTenantless,
		},
		Tenant:   &config.TenantConfig{EnableRBAC: &enabled},
		OIDCAuth: &config.OIDCAuthConfig{IssuerURL: "https://sid-fixture.invalid"},
	}
	tenants := platformBrowserTenants{db: db}
	members := localBrowserMembers{db: db}
	svc := service.NewUserService(cfg, users, repository.NewAuthTokenRepository(db), tenants, members, nil)
	auth := NewAuthHandler(cfg, svc, tenants, nil, nil)
	handler := &SystemHandler{
		cfg:      cfg,
		userSvc:  svc,
		auditSvc: service.NewAuditLogService(repository.NewAuditLogRepository(db)),
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(middleware.ErrorHandler())
	router.POST("/api/v1/auth/login", auth.Login)
	finished := make(chan struct{}, 1)
	if os.Getenv("PLATFORM_USER_HOLD_RECEIPT") != "" {
		router.POST("/__test/done", func(c *gin.Context) {
			select {
			case finished <- struct{}{}:
			default:
			}
			c.Status(http.StatusNoContent)
		})
	}
	routes := router.Group(
		"/api/v1/system/admin",
		middleware.Auth(tenants, svc, members, nil, cfg),
		middleware.RequireSystemAdmin(cfg),
	)
	routes.GET("/users", handler.ListUsers)
	routes.GET("/enterprise-users", handler.ListEnterpriseUsers)
	routes.POST("/users/status", handler.SetUserStatus)
	routes.POST("/users/create", handler.CreateSystemUser)
	routes.POST("/users/reset-password", handler.ResetUserPassword)
	routes.POST("/promote", handler.PromoteUserToSystemAdmin)
	routes.POST("/revoke", handler.RevokeSystemAdmin)
	routes.POST("/users/bulk", handler.BulkPlatformUsers)
	routes.GET("/users/:user_id/details", handler.PlatformUserDetails)
	server := httptest.NewServer(router)
	defer server.Close()
	call := func(method, path, token string, payload interface{}) (int, []byte) {
		body, err := json.Marshal(payload)
		require.NoError(t, err)
		request, err := http.NewRequest(method, server.URL+path, bytes.NewReader(body))
		require.NoError(t, err)
		request.Header.Set("Content-Type", "application/json")
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := http.DefaultClient.Do(request)
		require.NoError(t, err)
		defer func() { _ = response.Body.Close() }()
		var output bytes.Buffer
		_, err = output.ReadFrom(response.Body)
		require.NoError(t, err)
		return response.StatusCode, output.Bytes()
	}
	login := func(email string) string {
		status, body := call("POST", "/api/v1/auth/login", "", map[string]string{"email": email, "password": password})
		require.Equal(t, 200, status, string(body))
		var response struct {
			Token string `json:"token"`
		}
		require.NoError(t, json.Unmarshal(body, &response))
		require.NotEmpty(t, response.Token)
		return response.Token
	}
	adminToken := login("admin@example.test")
	code, body := call("GET", "/api/v1/system/admin/users?limit=20", adminToken, nil)
	require.Equal(t, 200, code, string(body))
	var page ListAllUsersResponse
	require.NoError(t, json.Unmarshal(body, &page))
	require.Len(t, page.Users, 20)
	require.True(t, page.HasMore)
	code, body = call("GET", "/api/v1/system/admin/users?q=employee-26", adminToken, nil)
	require.Equal(t, 200, code)
	require.NoError(t, json.Unmarshal(body, &page))
	require.Len(t, page.Users, 1)
	require.Equal(t, "oa", page.Users[0].AuthSource)
	for _, email := range []string{"employee-01@example.test", "space-admin@example.test"} {
		token := login(email)
		status, _ := call("GET", "/api/v1/system/admin/users", token, nil)
		require.Equal(t, 403, status)
	}
	request, err := http.NewRequest("GET", server.URL+"/api/v1/system/admin/users", nil)
	require.NoError(t, err)
	request.Header.Set("X-API-Key", "fixture-not-a-platform-user")
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	require.Equal(t, 401, response.StatusCode)
	_ = response.Body.Close()
	oldToken := login("employee-02@example.test")
	employee, err := users.GetUserByID(context.Background(), "employee-02")
	require.NoError(t, err)
	code, body = call(
		"POST",
		"/api/v1/system/admin/users/status",
		adminToken,
		map[string]interface{}{"user_id": employee.ID, "is_active": false, "expected_updated_at": employee.UpdatedAt},
	)
	require.Equal(t, 200, code, string(body))
	_, _, err = svc.ValidateToken(context.Background(), oldToken)
	require.Error(t, err)
	code, _ = call(
		"POST",
		"/api/v1/system/admin/users/status",
		adminToken,
		map[string]interface{}{"user_id": employee.ID, "is_active": true, "expected_updated_at": employee.UpdatedAt},
	)
	require.Equal(t, 409, code)
	code, _ = call(
		"POST",
		"/api/v1/system/admin/users/reset-password",
		adminToken,
		map[string]string{"email": "employee-26@example.test", "new_password": "Replacement-2026!"},
	)
	require.Equal(t, 400, code)
	if receipt := os.Getenv("PLATFORM_USER_HOLD_RECEIPT"); receipt != "" {
		metadata, err := json.Marshal(map[string]string{"url": server.URL})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(receipt, metadata, 0o600))
		select {
		case <-finished:
		case <-time.After(4 * time.Minute):
			t.Fatal("interactive test deadline exceeded")
		}
		return
	}
	if os.Getenv("PLATFORM_USER_BROWSER") != "1" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, "node", "tests/platform-users/browser.mjs")
	command.Dir = "../../frontend"
	command.Env = append(os.Environ(), "PLATFORM_USER_BACKEND="+server.URL, "PLATFORM_USER_PASSWORD="+password)
	output, err := command.CombinedOutput()
	require.NoError(t, err, string(output))
	t.Log(string(output))
}
