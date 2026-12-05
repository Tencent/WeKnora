package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler/session"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestArtifactPurgeRequiresFullAccessKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	g := &rbacGuards{}
	RegisterSessionRoutes(gin.New().Group("/api/v1"), &session.Handler{}, nil, g)
	policy := mustLookupAPIKeyPolicy(t, g, http.MethodDelete, "/api/v1/sessions/:id/artifacts")
	require.True(t, policy.RequireFullAccess)
	require.Empty(t, policy.Capabilities, "chat capability must not grant tenant-wide physical cleanup")
}

func TestArtifactPurgeRejectsNonAdministrators(t *testing.T) {
	for _, role := range []types.TenantRole{types.TenantRoleViewer, types.TenantRoleContributor} {
		t.Run(string(role), func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			enforce := true
			g := &rbacGuards{cfg: &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enforce}}}
			r := gin.New()
			r.Use(func(c *gin.Context) {
				c.Request = c.Request.WithContext(types.WithCaller(c.Request.Context(), types.Caller{
					TenantID: 7, UserID: "member", Role: role,
				}))
				c.Next()
			})
			RegisterSessionRoutes(r.Group("/api/v1"), &session.Handler{}, nil, g)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/api/v1/sessions/s/artifacts", nil))
			require.Equal(t, http.StatusForbidden, w.Code)
		})
	}
}
