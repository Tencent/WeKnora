package session

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
)

// The marker includes \" so a redactor that stops at the first quote would
// leak its tail.
const secretMarker = `scope-\"marker-5d1e`

type secretsTestEnv struct {
	db      *gorm.DB
	secrets *service.SessionSecretService
	engine  *gin.Engine
	caller  context.Context
}

// Use the real session lookup, including its fallback for legacy ownerless rows.
func newSecretsTestEnv(t *testing.T) *secretsTestEnv {
	t.Helper()
	t.Setenv("SYSTEM_AES_KEY", "0123456789abcdef0123456789abcdef")
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.Tenant{}, &types.Session{}, &types.SessionSecret{}))
	require.NoError(t, db.Exec("CREATE TABLE im_channel_sessions (session_id TEXT)").Error)
	require.NoError(t, db.Create(&types.Tenant{ID: 7}).Error)
	for id, owner := range map[string]any{
		"mine": "alice", "other": "bob", "empty": "", "null": nil,
		"api":      types.SessionOwnerAPITenantKeyPrefix + "7:11",
		"external": types.SessionOwnerAPIExternalUserPrefix + "7:中文用户",
	} {
		require.NoError(t, db.Table("sessions").Create(map[string]any{
			"id": id, "tenant_id": 7, "user_id": owner,
		}).Error)
	}
	secrets := service.NewSessionSecretService(repository.NewSessionSecretRepository(db))
	h := &Handler{sessionService: service.NewSessionService(
		nil, repository.NewSessionRepository(db), nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		service.HostSandboxManager{}, nil, nil, nil, nil, nil,
	)}
	h.SetSessionSecrets(secrets)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(middleware.Logger(), middleware.ErrorHandler())
	group := engine.Group("/api/v1/sessions")
	group.GET("/:id/secrets", h.ListSessionSecrets)
	group.PUT("/:id/secrets/:name", h.SetSessionSecret)
	group.DELETE("/:id/secrets/:name", h.DeleteSessionSecret)
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "alice")
	return &secretsTestEnv{db: db, secrets: secrets, engine: engine, caller: ctx}
}

func (e *secretsTestEnv) do(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(e.caller, method, "/api/v1/sessions/"+path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func secretBody(t *testing.T, value string, expiresAt *time.Time) string {
	t.Helper()
	raw, err := json.Marshal(SetSessionSecretRequest{Secret: value, ExpiresAt: expiresAt})
	require.NoError(t, err)
	return string(raw)
}

func TestSessionSecretRoutesNeverReturnTheValue(t *testing.T) {
	env := newSecretsTestEnv(t)
	testSessionSecretRoundTrip(t, env, "mine")

	api := context.WithValue(env.caller, types.UserIDContextKey, "system-7")
	api = types.WithTenantAPIKeyScope(api, types.TenantAPIKeyScope{KeyID: 11})
	env.caller = types.WithPrincipal(api, types.Principal{Type: types.PrincipalAPITenant, ID: "7"})
	testSessionSecretRoundTrip(t, env, "api")
	env.caller = types.WithPrincipal(api, types.Principal{Type: types.PrincipalAPIExternalUser, ID: "7:中文用户"})
	testSessionSecretRoundTrip(t, env, "external")
}

func testSessionSecretRoundTrip(t *testing.T, env *secretsTestEnv, id string) {
	t.Helper()
	expiresAt := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	path := id + "/secrets/scope_token"

	rec := env.do(t, http.MethodPut, path, secretBody(t, secretMarker, &expiresAt))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotContains(t, rec.Body.String(), "marker-5d1e")

	rec = env.do(t, http.MethodGet, id+"/secrets", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotContains(t, rec.Body.String(), "marker-5d1e")
	var listed struct {
		Data map[string]types.SessionSecretStatus `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listed))
	require.True(t, listed.Data["scope_token"].Configured)
	require.NotNil(t, listed.Data["scope_token"].ExpiresAt)
	require.True(t, expiresAt.Equal(*listed.Data["scope_token"].ExpiresAt))

	values, err := env.secrets.SessionSecrets(env.caller, 7, id, []string{"scope_token"})
	require.NoError(t, err)
	require.Equal(t, secretMarker, values["scope_token"])

	rec = env.do(t, http.MethodDelete, path, "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = env.do(t, http.MethodDelete, path, "")
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestSessionSecretRoutesAreOwnerOnly(t *testing.T) {
	env := newSecretsTestEnv(t)
	for _, id := range []string{"mine", "other", "api", "empty", "null"} {
		require.NoError(t, env.secrets.Set(t.Context(), 7, id, "token", "v", nil))
	}
	var before, after []types.SessionSecret
	require.NoError(t, env.db.Order("session_id").Find(&before).Error)

	// Admins may read API sessions in the console, but never their secrets.
	admin := context.WithValue(env.caller, types.TenantRoleContextKey, types.TenantRoleAdmin)
	anonymous := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
	for _, tc := range []struct {
		caller context.Context
		id     string
	}{
		{admin, "other"},
		{admin, "api"},
		{admin, "empty"},
		{admin, "null"},
		{admin, "unknown"},
		{anonymous, "mine"},
		{anonymous, "empty"},
	} {
		env.caller = tc.caller
		path := tc.id + "/secrets"
		for _, req := range []struct{ method, path, body string }{
			{http.MethodGet, path, ""},
			{http.MethodPut, path + "/token", secretBody(t, "replaced", nil)},
			{http.MethodDelete, path + "/token", ""},
		} {
			rec := env.do(t, req.method, req.path, req.body)
			require.Equal(t, http.StatusNotFound, rec.Code, "%s %s", req.method, req.path)
		}
	}
	require.NoError(t, env.db.Order("session_id").Find(&after).Error)
	require.Equal(t, before, after, "denied requests must not change stored secrets")
}

func TestSetSessionSecretRejectsInvalidInput(t *testing.T) {
	env := newSecretsTestEnv(t)
	past := time.Now().Add(-time.Minute)
	for name, tc := range map[string]struct{ path, body string }{
		"bad name":     {"mine/secrets/Scope-Token", secretBody(t, "v", nil)},
		"empty secret": {"mine/secrets/token", secretBody(t, "", nil)},
		"CRLF":         {"mine/secrets/token", secretBody(t, "v\r\nX-Evil: 1", nil)},
		"oversized": {
			"mine/secrets/token", secretBody(t, strings.Repeat("a", types.SessionSecretMaxBytes+1), nil),
		},
		"past expiry":     {"mine/secrets/token", secretBody(t, "v", &past)},
		"malformed JSON":  {"mine/secrets/token", `{"secret":"` + secretMarker + `", "expires_at": 5}`},
		"not RFC 3339":    {"mine/secrets/token", `{"secret":"v","expires_at":"tomorrow"}`},
		"body over limit": {"mine/secrets/token", secretBody(t, strings.Repeat("a", 70<<10), nil)},
	} {
		t.Run(name, func(t *testing.T) {
			rec := env.do(t, http.MethodPut, tc.path, tc.body)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.NotContains(t, rec.Body.String(), "marker-5d1e")
		})
	}
	listed, err := env.secrets.List(context.Background(), 7, "mine")
	require.NoError(t, err)
	require.Empty(t, listed)
}

func TestSessionSecretRoutesRefuseWithoutEncryptionKey(t *testing.T) {
	env := newSecretsTestEnv(t)
	t.Setenv("SYSTEM_AES_KEY", "")
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "mine/secrets", ""},
		{http.MethodPut, "mine/secrets/token", secretBody(t, "v", nil)},
		{http.MethodDelete, "mine/secrets/token", ""},
	} {
		rec := env.do(t, tc.method, tc.path, tc.body)
		require.Equal(t, http.StatusServiceUnavailable, rec.Code, "%s %s", tc.method, tc.path)
	}
}

func TestSetSessionSecretRequestLogOmitsTheValue(t *testing.T) {
	env := newSecretsTestEnv(t)
	var logBuf bytes.Buffer
	logger.SetOutput(&logBuf)
	t.Cleanup(func() { logger.SetOutput(os.Stdout) })

	rec := env.do(t, http.MethodPut, "mine/secrets/scope_token", secretBody(t, secretMarker, nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = env.do(t, http.MethodPut, "mine/secrets/scope_token", `{"secret":"`+secretMarker+`", "expires_at": 5}`)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	out := logBuf.String()
	require.Contains(t, out, "/api/v1/sessions/mine/secrets/scope_token", "the request itself is still logged")
	require.NotContains(t, out, "marker-5d1e")
}
