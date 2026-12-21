package router

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type workspaceStoreCaller struct {
	name                string
	role                types.TenantRole
	systemAdmin         bool
	canAccessAllTenants bool
	apiKeyScope         *types.TenantAPIKeyScope
}

// The dedicated-store binding opens an outbound connection, runs DDL and is
// irreversible. Workspace Admin+ (Owner included), system administrators and
// API keys carrying one of the declared capabilities may use it, but the role
// gate must hold even while tenant-RBAC enforcement is switched off, the
// declared policy must stay fail-closed for unrelated keys, and :id must not
// let a caller reach another workspace.
func TestWorkspaceStoreRoutesRequireActiveWorkspaceAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Tenant{}))
	require.NoError(t, db.Create(&types.Tenant{ID: 1001}).Error)
	h := handler.NewWorkspaceStoreHandler(db)

	allowed := []workspaceStoreCaller{
		{name: "admin", role: types.TenantRoleAdmin},
		{name: "owner", role: types.TenantRoleOwner},
		{name: "system-admin-with-viewer-role", role: types.TenantRoleViewer, systemAdmin: true},
		{name: "cross-tenant-superuser", role: types.TenantRoleViewer, canAccessAllTenants: true},
		{
			name: "tenant-full-access-api-key", role: types.TenantRoleOwner,
			apiKeyScope: &types.TenantAPIKeyScope{
				KeyID: 1, ScopeType: types.APIKeyScopeTenant, FullAccess: true,
			},
		},
		{
			name: "tenant-settings-api-key",
			apiKeyScope: &types.TenantAPIKeyScope{
				KeyID: 2, ScopeType: types.APIKeyScopeTenant,
				Capabilities: types.StringArray{string(types.APIKeyCapabilityManageTenantSettings)},
			},
		},
		{
			name: "platform-provisioning-api-key",
			apiKeyScope: &types.TenantAPIKeyScope{
				KeyID: 3, ScopeType: types.APIKeyScopePlatform,
				Capabilities: types.StringArray{string(types.APIKeyCapabilitySystemTenantsManage)},
			},
		},
	}
	denied := []workspaceStoreCaller{
		{name: "viewer", role: types.TenantRoleViewer},
		{name: "contributor", role: types.TenantRoleContributor},
		{
			name: "tenant-retrieve-only-api-key",
			apiKeyScope: &types.TenantAPIKeyScope{
				KeyID: 4, ScopeType: types.APIKeyScopeTenant,
				Capabilities: types.StringArray{string(types.APIKeyCapabilityRetrieve)},
			},
		},
		{
			name: "platform-unrelated-capability-api-key",
			apiKeyScope: &types.TenantAPIKeyScope{
				KeyID: 5, ScopeType: types.APIKeyScopePlatform,
				Capabilities: types.StringArray{string(types.APIKeyCapabilitySystemAuditRead)},
			},
		},
	}

	const path = "/api/v1/system/admin/tenants/1001/workspace-store"
	const routePath = "/api/v1/system/admin/tenants/:id/workspace-store"

	for _, enforceRBAC := range []bool{false, true} {
		enforce := enforceRBAC
		cfg := &config.Config{Tenant: &config.TenantConfig{
			EnableRBAC:              &enforce,
			EnableCrossTenantAccess: true,
		}}
		g := &rbacGuards{cfg: cfg, apiKeyAuthorizer: middleware.NewAPIKeyRouteAuthorizer()}

		var active workspaceStoreCaller
		r := gin.New()
		r.Use(middleware.ErrorHandler())
		v1 := r.Group("/api/v1")
		v1.Use(func(c *gin.Context) {
			ctx := types.WithCaller(c.Request.Context(), types.Caller{
				TenantID: 1001, UserID: active.name, Role: active.role,
			})
			ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(1001))
			ctx = context.WithValue(ctx, types.SystemAdminContextKey, active.systemAdmin)
			if active.canAccessAllTenants {
				ctx = context.WithValue(ctx, types.UserContextKey, &types.User{
					ID: active.name, CanAccessAllTenants: true,
				})
			}
			if active.apiKeyScope != nil {
				ctx = types.WithTenantAPIKeyScope(ctx, *active.apiKeyScope)
			}
			c.Request = c.Request.WithContext(ctx)
			c.Next()
		})
		v1.Use(g.apiKeyAuthorizer.Middleware())
		RegisterWorkspaceStoreRoutes(v1, h, g)
		g.assertAPIKeyPoliciesMatchRoutes(r)

		for _, method := range []string{http.MethodGet, http.MethodPut} {
			policy, declared := g.apiKeyAuthorizer.Lookup(method, routePath)
			require.True(t, declared, "%s must declare an API-key policy", method)
			require.True(t, policy.RequireFullAccess, "full-access tenant keys must be admitted")
			require.False(t, policy.PlatformOnly, "tenant keys must not be excluded")
			require.Contains(t, policy.Capabilities, types.APIKeyCapabilityManageTenantSettings)
			require.Contains(t, policy.Capabilities, types.APIKeyCapabilitySystemTenantsManage)
		}

		label := "rbac=" + strconv.FormatBool(enforceRBAC)
		for _, tc := range allowed {
			t.Run(tc.name+"/"+label, func(t *testing.T) {
				active = tc
				w := serveWorkspaceStoreRequest(r, http.MethodGet, path, "")
				require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
				require.Contains(t, w.Body.String(), `"success":true`)

				// An empty PUT body fails binding validation before any outbound
				// probe, so 400 (not 403) proves the same guard chain let it in.
				w = serveWorkspaceStoreRequest(r, http.MethodPut, path, "{}")
				require.NotEqual(t, http.StatusForbidden, w.Code, "body=%s", w.Body.String())
			})
		}
		for _, tc := range denied {
			t.Run(tc.name+"/"+label, func(t *testing.T) {
				active = tc
				for _, method := range []string{http.MethodGet, http.MethodPut} {
					body := ""
					if method == http.MethodPut {
						body = "{}"
					}
					w := serveWorkspaceStoreRequest(r, method, path, body)
					require.Equal(t, http.StatusForbidden, w.Code, "%s body=%s", method, w.Body.String())
				}
			})
		}

		// An Owner of tenant 1001 must not bind tenant 2002 by editing the URL.
		t.Run("cross-workspace-id/"+label, func(t *testing.T) {
			active = workspaceStoreCaller{name: "owner", role: types.TenantRoleOwner}
			w := serveWorkspaceStoreRequest(r, http.MethodGet,
				"/api/v1/system/admin/tenants/2002/workspace-store", "")
			require.Equal(t, http.StatusForbidden, w.Code, "body=%s", w.Body.String())
			require.NotContains(t, w.Body.String(), `"success":true`)
		})

		// API keys get the same confinement: a platform key selects its
		// workspace through X-Tenant-ID (the injected ctx tenant here), not :id.
		t.Run("api-key-cross-workspace-id/"+label, func(t *testing.T) {
			active = workspaceStoreCaller{
				name: "platform-provisioning-api-key",
				apiKeyScope: &types.TenantAPIKeyScope{
					KeyID: 3, ScopeType: types.APIKeyScopePlatform,
					Capabilities: types.StringArray{string(types.APIKeyCapabilitySystemTenantsManage)},
				},
			}
			w := serveWorkspaceStoreRequest(r, http.MethodGet,
				"/api/v1/system/admin/tenants/2002/workspace-store", "")
			require.Equal(t, http.StatusForbidden, w.Code, "body=%s", w.Body.String())
		})

		// A system administrator keeps the pre-existing ability to address a
		// workspace that is not their active one (the row itself is missing).
		t.Run("system-admin-other-workspace/"+label, func(t *testing.T) {
			active = workspaceStoreCaller{
				name: "system-admin", role: types.TenantRoleViewer, systemAdmin: true,
			}
			w := serveWorkspaceStoreRequest(r, http.MethodGet,
				"/api/v1/system/admin/tenants/2002/workspace-store", "")
			require.NotEqual(t, http.StatusForbidden, w.Code, "body=%s", w.Body.String())
		})
	}
}

func serveWorkspaceStoreRequest(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}
