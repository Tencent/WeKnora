package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestWikiDocumentProgressUsesExistingKnowledgeBaseManagementGuards(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, actor := range []struct {
		name, user string
		role       types.TenantRole
		tenant     uint64
		status     int
	}{
		{"KB creator", "creator", types.TenantRoleContributor, 1, http.StatusServiceUnavailable},
		{"workspace admin", "administrator", types.TenantRoleAdmin, 1, http.StatusServiceUnavailable},
		{"other contributor", "other", types.TenantRoleContributor, 1, http.StatusForbidden},
		{"viewer", "other", types.TenantRoleViewer, 1, http.StatusForbidden},
		{"foreign tenant admin", "administrator", types.TenantRoleAdmin, 2, http.StatusForbidden},
	} {
		for _, action := range []struct{ method, suffix string }{
			{http.MethodGet, ""}, {http.MethodGet, "/doc"}, {http.MethodPost, "/start"},
		} {
			t.Run(actor.name+action.method+action.suffix, func(t *testing.T) {
				enforced := true
				g := &rbacGuards{
					cfg:       &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enforced}},
					kbService: tenantKBLookupFixture(),
					wikiKBCreator: func(*gin.Context) (string, error) {
						return "creator", nil
					},
				}
				r := gin.New()
				r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
					ctx := context.WithValue(c.Request.Context(), types.TenantIDContextKey, actor.tenant)
					ctx = context.WithValue(ctx, types.TenantRoleContextKey, actor.role)
					ctx = context.WithValue(ctx, types.UserIDContextKey, actor.user)
					c.Request = c.Request.WithContext(ctx)
					c.Set(types.TenantIDContextKey.String(), actor.tenant)
					c.Next()
				})
				RegisterWikiDocumentProgressRoutes(r.Group("/api/v1"), &handler.SystemHandler{}, g)
				w := httptest.NewRecorder()
				url := "/api/v1/knowledgebase/kb-allowed/wiki/document-progress" + action.suffix
				req := httptest.NewRequest(action.method, url, strings.NewReader(`{"count":1}`))
				req.Header.Set("Content-Type", "application/json")
				r.ServeHTTP(w, req)
				require.Equal(t, actor.status, w.Code, w.Body.String())
			})
		}
	}
}

func TestWikiDocumentProgressScopesAPIKeysWithoutPlatformCapability(t *testing.T) {
	for _, capability := range []types.APIKeyCapability{
		types.APIKeyCapabilityIngest, types.APIKeyCapabilityRetrieve,
	} {
		scope := &types.TenantAPIKeyScope{
			KnowledgeBaseIDs: types.StringArray{"kb-allowed"},
			Capabilities:     types.StringArray{string(capability)},
		}
		r := newKBRouteTestEngine(t, 1, tenantKBLookupFixture(), scope, func(v1 *gin.RouterGroup, g *rbacGuards) {
			v1.Use(g.ensureAPIKeyAuthorizer().Middleware())
			RegisterWikiDocumentProgressRoutes(v1, &handler.SystemHandler{}, g)
		})
		for _, path := range []string{"kb-allowed", "kb-other"} {
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost,
				"/api/v1/knowledgebase/"+path+"/wiki/document-progress/start", strings.NewReader(`{"count":1}`))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			status := http.StatusForbidden
			if capability == types.APIKeyCapabilityIngest && path == "kb-allowed" {
				status = http.StatusServiceUnavailable
			}
			require.Equal(t, status, w.Code, w.Body.String())
		}
	}

	g := &rbacGuards{}
	r := gin.New()
	RegisterWikiDocumentProgressRoutes(r.Group("/api/v1"), &handler.SystemHandler{}, g)
	policy := mustLookupAPIKeyPolicy(t, g, http.MethodPost,
		"/api/v1/knowledgebase/:kb_id/wiki/document-progress/start")
	require.True(t, policy.RequireFullAccess)
	require.True(t, policyHasCapability(policy, types.APIKeyCapabilityIngest))
	require.False(t, policyHasCapability(policy, types.APIKeyCapabilitySystemRuntimeManage))
}

func TestWikiDocumentProgressManagementEnforcedDuringContentRollout(t *testing.T) {
	for _, actor := range []struct {
		user   string
		role   types.TenantRole
		status int
	}{
		{"other", types.TenantRoleViewer, http.StatusForbidden},
		{"creator", types.TenantRoleContributor, http.StatusNoContent},
		{"administrator", types.TenantRoleAdmin, http.StatusNoContent},
	} {
		disabled := false
		cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &disabled}}
		g := &rbacGuards{
			cfg: cfg, wikiKBCreator: func(*gin.Context) (string, error) { return "creator", nil },
		}
		r := gin.New()
		r.Use(func(c *gin.Context) {
			ctx := context.WithValue(c.Request.Context(), types.UserIDContextKey, actor.user)
			ctx = context.WithValue(ctx, types.TenantRoleContextKey, actor.role)
			c.Request = c.Request.WithContext(ctx)
			c.Next()
		})
		finish := func(c *gin.Context) { c.Status(http.StatusNoContent) }
		r.GET("/tasks", g.WikiTaskManager(), finish)
		r.GET("/existing-content", g.OwnedWikiKBOrAdmin(), finish)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tasks", nil))
		require.Equal(t, actor.status, w.Code, w.Body.String())
		require.False(t, *cfg.Tenant.EnableRBAC, "must not change global content permissions")
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/existing-content", nil))
		require.Equal(t, http.StatusNoContent, w.Code, "existing rollout behavior is unchanged")
	}
}
