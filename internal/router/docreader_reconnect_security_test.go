package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDocReaderReconnectRequiresSystemAdminJWT(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, rbac := range []bool{false, true} {
		for _, tc := range []struct {
			name  string
			role  types.TenantRole
			admin bool
			key   *types.TenantAPIKeyScope
			want  int
		}{
			{"viewer", types.TenantRoleViewer, false, nil, 403},
			{"admin", types.TenantRoleAdmin, false, nil, 403},
			{"owner", types.TenantRoleOwner, false, nil, 403},
			{"workspace-key", types.TenantRoleOwner, true, &types.TenantAPIKeyScope{}, 403},
			{"platform-key", types.TenantRoleOwner, true, &types.TenantAPIKeyScope{ScopeType: types.APIKeyScopePlatform}, 403},
			// Invalid JSON reaches binding only after authorization succeeds.
			{"system-admin", types.TenantRoleViewer, true, nil, 400},
		} {
			t.Run(tc.name+map[bool]string{true: "/rbac", false: "/no-rbac"}[rbac], func(t *testing.T) {
				cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &rbac}}
				g := &rbacGuards{cfg: cfg}
				r := gin.New()
				r.Use(func(c *gin.Context) {
					ctx := context.WithValue(c.Request.Context(), types.SystemAdminContextKey, tc.admin)
					ctx = context.WithValue(ctx, types.TenantRoleContextKey, tc.role)
					if tc.key != nil {
						ctx = types.WithTenantAPIKeyScope(ctx, *tc.key)
					}
					c.Request = c.Request.WithContext(ctx)
				})
				RegisterSystemRoutes(r.Group("/api/v1"), &handler.SystemHandler{}, g)
				_, declared := g.apiKeyAuthorizer.Lookup(http.MethodPost, "/api/v1/system/docreader/reconnect")
				require.False(t, declared)
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/system/docreader/reconnect", strings.NewReader(`{}`)))
				require.Equal(t, tc.want, w.Code)
			})
		}
	}
}
