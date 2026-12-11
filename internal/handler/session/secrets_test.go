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

// secretsSessionService returns sessions with their workspace, as the real
// repository does; secrets are stored under the session's tenant.
type secretsSessionService struct{ modeSessionService }

func (s secretsSessionService) GetOwnedSession(ctx context.Context, id string) (*types.Session, error) {
	session, err := s.modeSessionService.GetOwnedSession(ctx, id)
	if session != nil {
		session.TenantID = 7
	}
	return session, err
}

type secretsTestEnv struct {
	db      *gorm.DB
	secrets *service.SessionSecretService
	engine  *gin.Engine
}

// newSecretsTestEnv serves the secret routes for a caller who owns "mine" and
// can only read "readonly", over the real service and a SQLite store.
func newSecretsTestEnv(t *testing.T) *secretsTestEnv {
	t.Helper()
	t.Setenv("SYSTEM_AES_KEY", "0123456789abcdef0123456789abcdef")
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.Session{}, &types.SessionSecret{}))
	for _, id := range []string{"mine", "readonly"} {
		require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).
			Create(&types.Session{ID: id, TenantID: 7}).Error)
	}
	secrets := service.NewSessionSecretService(repository.NewSessionSecretRepository(db))
	h := &Handler{sessionService: secretsSessionService{modeSessionService{
		owned:    map[string]bool{"mine": true},
		readOnly: map[string]bool{"readonly": true},
	}}}
	h.SetSessionSecrets(secrets)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(middleware.Logger(), middleware.ErrorHandler())
	group := engine.Group("/api/v1/sessions")
	group.GET("/:id/secrets", h.ListSessionSecrets)
	group.PUT("/:id/secrets/:name", h.SetSessionSecret)
	group.DELETE("/:id/secrets/:name", h.DeleteSessionSecret)
	return &secretsTestEnv{db: db, secrets: secrets, engine: engine}
}

func (e *secretsTestEnv) do(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/api/v1/sessions/"+path, bytes.NewBufferString(body))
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
	expiresAt := time.Now().Add(time.Hour).UTC().Truncate(time.Second)

	rec := env.do(t, http.MethodPut, "mine/secrets/scope_token", secretBody(t, secretMarker, &expiresAt))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotContains(t, rec.Body.String(), "marker-5d1e")

	rec = env.do(t, http.MethodGet, "mine/secrets", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotContains(t, rec.Body.String(), "marker-5d1e")
	var listed struct {
		Data map[string]types.SessionSecretStatus `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listed))
	require.True(t, listed.Data["scope_token"].Configured)
	require.NotNil(t, listed.Data["scope_token"].ExpiresAt)
	require.True(t, expiresAt.Equal(*listed.Data["scope_token"].ExpiresAt))

	values, err := env.secrets.SessionSecrets(context.Background(), 7, "mine", []string{"scope_token"})
	require.NoError(t, err)
	require.Equal(t, secretMarker, values["scope_token"])

	rec = env.do(t, http.MethodDelete, "mine/secrets/scope_token", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = env.do(t, http.MethodDelete, "mine/secrets/scope_token", "")
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestSessionSecretRoutesAreOwnerOnly(t *testing.T) {
	env := newSecretsTestEnv(t)
	require.NoError(t, env.secrets.Set(context.Background(), 7, "readonly", "token", "v", nil))
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "readonly/secrets", ""},
		{http.MethodPut, "readonly/secrets/token", secretBody(t, "replaced", nil)},
		{http.MethodDelete, "readonly/secrets/token", ""},
		{http.MethodPut, "unknown/secrets/token", secretBody(t, "v", nil)},
	} {
		rec := env.do(t, tc.method, tc.path, tc.body)
		require.Equal(t, http.StatusNotFound, rec.Code, "%s %s", tc.method, tc.path)
	}
	values, err := env.secrets.SessionSecrets(context.Background(), 7, "readonly", []string{"token"})
	require.NoError(t, err)
	require.Equal(t, "v", values["token"], "a reader cannot change or delete the owner's secret")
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
