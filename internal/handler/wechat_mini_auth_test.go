package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type miniTestUsers struct {
	interfaces.UserService
	current   *types.User
	byID      map[string]*types.User
	passwords map[string]string
	created   int
}

func (s *miniTestUsers) Register(_ context.Context, request *types.RegisterRequest) (*types.User, error) {
	s.created++
	id := fmt.Sprintf("wx-user-%d", s.created)
	user := &types.User{ID: id, Email: request.Email, Username: request.Username, TenantID: 10, IsActive: true}
	s.byID[id] = user
	return user, nil
}
func (s *miniTestUsers) GetUserByID(_ context.Context, id string) (*types.User, error) {
	if user := s.byID[id]; user != nil {
		return user, nil
	}
	return nil, gorm.ErrRecordNotFound
}
func (s *miniTestUsers) GetUserByEmail(_ context.Context, address string) (*types.User, error) {
	for _, user := range s.byID {
		if user.Email == address {
			return user, nil
		}
	}
	return nil, service.ErrUserNotFound
}
func (s *miniTestUsers) GetCurrentUser(context.Context) (*types.User, error) { return s.current, nil }
func (s *miniTestUsers) GenerateTokens(_ context.Context, user *types.User) (string, string, error) {
	return "native-access-" + user.ID, "native-refresh-" + user.ID, nil
}
func (s *miniTestUsers) ValidatePassword(_ context.Context, id, value string) error {
	if expected, ok := s.passwords[id]; ok && expected == value {
		return nil
	}
	return errors.New("invalid password")
}

type miniTransport func(*http.Request) (*http.Response, error)

func (t miniTransport) RoundTrip(req *http.Request) (*http.Response, error) { return t(req) }

func wechatMiniTestHandler(t *testing.T, mode string) (*AuthHandler, *miniTestUsers) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "mini.sqlite")), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	require.NoError(t, db.Exec(`CREATE TABLE wechat_mini_bindings (
		app_id TEXT NOT NULL, subject TEXT NOT NULL, user_id TEXT,
		pending_email TEXT NOT NULL DEFAULT '', lease TEXT NOT NULL DEFAULT '', lease_until INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (app_id, subject), UNIQUE (app_id, user_id)
	)`).Error)
	migration, err := os.ReadFile("../../migrations/sqlite/000055_wechat_notice_delivery.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(migration)).Error)
	users := &miniTestUsers{byID: map[string]*types.User{}, passwords: map[string]string{}}
	handler := NewAuthHandler(&config.Config{Auth: &config.AuthConfig{RegistrationMode: mode}}, users, nil, nil, nil)
	used := map[string]bool{}
	handler.wechatMini = &wechatMiniAuth{db: db, appID: "wx-fixture", secret: "private-fixture", client: &http.Client{
		Transport: miniTransport(func(req *http.Request) (*http.Response, error) {
			require.Equal(t, "api.weixin.qq.com", req.URL.Host)
			require.Equal(t, "/sns/jscode2session", req.URL.Path)
			require.Equal(t, "wx-fixture", req.URL.Query().Get("appid"))
			require.Equal(t, "private-fixture", req.URL.Query().Get("secret"))
			code := req.URL.Query().Get("js_code")
			subject := strings.SplitN(code, "-", 2)[0]
			body := fmt.Sprintf(`{"openid":"%s","session_key":"must-not-leave-server"}`, subject)
			if used[code] || code == "expired" {
				body = `{"errcode":40163}`
			}
			used[code] = true
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
		}),
	}}
	return handler, users
}

func invokeWechatMini(handler func(*gin.Context), body string) *httptest.ResponseRecorder {
	res := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(res)
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	handler(c)
	return res
}

func TestWechatMiniNativeLoginReusesVerifiedIdentity(t *testing.T) {
	h, users := wechatMiniTestHandler(t, config.AuthRegistrationModeSelfServe)
	first := invokeWechatMini(h.WechatMiniLogin, `{"code":"openid1-first"}`)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	var result types.LoginResponse
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &result))
	require.Equal(t, "native-access-"+result.User.ID, result.Token)
	require.Equal(t, 1, users.created)
	require.NotContains(t, first.Body.String(), "must-not-leave-server")
	require.NotContains(t, first.Body.String(), "openid1")

	repeated := invokeWechatMini(h.WechatMiniLogin, `{"code":"openid1-second"}`)
	require.Equal(t, http.StatusOK, repeated.Code)
	require.Contains(t, repeated.Body.String(), result.User.ID)
	require.Equal(t, 1, users.created)
	replayed := invokeWechatMini(h.WechatMiniLogin, `{"code":"openid1-second"}`)
	require.Equal(t, http.StatusBadRequest, replayed.Code)
	require.Equal(t, 1, users.created)
}

func TestWechatMiniAuthConfigReflectsProvider(t *testing.T) {
	h, _ := wechatMiniTestHandler(t, config.AuthRegistrationModeInviteOnly)
	check := func(enabled bool) {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/auth/config", nil)
		h.GetAuthConfig(ctx)
		require.Equal(t, http.StatusOK, recorder.Code)
		var result map[string]any
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result))
		require.Equal(t, config.AuthRegistrationModeInviteOnly, result["registration_mode"])
		require.Equal(t, enabled, result["wechat_mini_enabled"])
	}
	check(true)
	h.wechatMini = nil
	check(false)
}

func TestWechatMiniInviteOnlyRequiresExistingAccountAndPassword(t *testing.T) {
	h, users := wechatMiniTestHandler(t, config.AuthRegistrationModeInviteOnly)
	require.Equal(t, http.StatusForbidden, invokeWechatMini(h.WechatMiniLogin, `{"code":"external-first"}`).Code)
	require.Zero(t, users.created)

	existing := &types.User{ID: "existing-user", Email: "owner@example.test", IsActive: true}
	users.current = existing
	users.byID[existing.ID] = existing
	users.passwords[existing.ID] = "known-password"
	require.Equal(t, http.StatusForbidden, invokeWechatMini(h.BindWechatMini, `{"code":"external-bind","password":"wrong"}`).Code)
	require.Equal(t, http.StatusOK, invokeWechatMini(h.BindWechatMini, `{"code":"external-bind","password":"known-password"}`).Code)
	login := invokeWechatMini(h.WechatMiniLogin, `{"code":"external-login"}`)
	require.Equal(t, http.StatusOK, login.Code)
	require.Contains(t, login.Body.String(), "native-access-existing-user")
	require.Equal(t, http.StatusConflict, invokeWechatMini(h.BindWechatMini, `{"code":"another-bind","password":"known-password"}`).Code)
	require.Equal(t, http.StatusForbidden, invokeWechatMini(h.UnbindWechatMini, `{"password":"wrong"}`).Code)
	require.Equal(t, http.StatusOK, invokeWechatMini(h.UnbindWechatMini, `{"password":"known-password"}`).Code)
	require.Equal(t, http.StatusForbidden, invokeWechatMini(h.WechatMiniLogin, `{"code":"external-after"}`).Code)
}
