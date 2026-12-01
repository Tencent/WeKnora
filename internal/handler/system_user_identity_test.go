package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestPlatformUserIdentityHTTP(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "users.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.User{}, &types.AuthToken{}))
	ctx := context.Background()
	repo := repository.NewUserRepository(db)
	for _, u := range []*types.User{
		{ID: "actor", Username: "admin", Email: "admin@example.com", IsSystemAdmin: true, IsActive: true, PasswordHash: "admin-hash"},
		{ID: "other-admin", Username: "other-admin", Email: "other-admin@example.com", IsSystemAdmin: true, IsActive: true},
		{ID: "inactive-admin", Username: "inactive-admin", Email: "inactive-admin@example.com", IsSystemAdmin: true, IsActive: false},
		{ID: "target", Username: "original", Email: "member@example.com", IsActive: true, PasswordHash: "member-hash"},
	} {
		require.NoError(t, repo.CreateUser(ctx, u))
	}
	require.NoError(t, db.Create(&types.AuthToken{ID: "access", UserID: "target", Token: "fixture-access", TokenType: "access_token", ExpiresAt: time.Now().Add(time.Hour)}).Error)
	require.NoError(t, db.Create(&types.AuthToken{ID: "refresh", UserID: "target", Token: "fixture-refresh", TokenType: "refresh_token", ExpiresAt: time.Now().Add(time.Hour)}).Error)
	h := &SystemHandler{userSvc: service.NewUserService(nil, repo, nil, nil, nil, nil)}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), types.UserIDContextKey, "actor"))
		c.Next()
	})
	const users = "/api/v1/system/admin/users"
	r.PATCH(users+"/:user_id/username", h.RenameUser)
	r.DELETE(users+"/:user_id", h.SoftDeleteUser)
	r.GET(users, h.ListUsers)
	call := func(method, path, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		return w.Body.String()
	}
	call(http.MethodPatch, users+"/target/username", `{"username":"  x  "}`, 400)
	call(http.MethodPatch, users+"/target/username", `{"username":"admin"}`, 409)
	payload := call(http.MethodPatch, users+"/target/username", `{"username":"  新用户名  "}`, 200)
	require.Contains(t, payload, "新用户名")
	require.NotContains(t, payload, "member-hash")
	stale, err := repo.GetUserByID(ctx, "target")
	require.NoError(t, err)
	require.Equal(t, "新用户名", stale.Username)
	require.Equal(t, "member@example.com", stale.Email)
	require.Equal(t, "member-hash", stale.PasswordHash)
	require.Contains(t, call(http.MethodGet, users+"?q=%E6%96%B0%E7%94%A8%E6%88%B7%E5%90%8D", "", 200), "member@example.com")
	call(http.MethodDelete, users+"/actor", "", 400)
	_, err = repo.SoftDeleteUser(ctx, "actor", "other", false)
	require.ErrorIs(t, err, repository.ErrCannotDeleteSystemAdmin)
	for _, id := range []string{"other-admin", "inactive-admin"} {
		call(http.MethodDelete, users+"/"+id, "", 400)
		var admin types.User
		require.NoError(t, db.First(&admin, "id = ?", id).Error)
	}
	call(http.MethodDelete, users+"/target", "", 204)
	require.NotContains(t, call(http.MethodGet, users, "", 200), "member@example.com")
	var deleted types.User
	require.NoError(t, db.Unscoped().First(&deleted, "id = ?", "target").Error)
	require.True(t, deleted.DeletedAt.Valid)
	var revoked int64
	require.NoError(t, db.Model(&types.AuthToken{}).Where("user_id = ? AND is_revoked = ?", "target", true).Count(&revoked).Error)
	require.EqualValues(t, 2, revoked)
	require.ErrorIs(t, repo.UpdateUser(ctx, stale), repository.ErrUserNotFound)
	call(http.MethodPatch, users+"/target/username", `{"username":"another"}`, 404)
	call(http.MethodPatch, users+"/actor/username", `{"username":"新用户名"}`, 409)
	call(http.MethodDelete, users+"/target", "", 404)
}
