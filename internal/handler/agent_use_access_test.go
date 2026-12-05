package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAgentUseAccessPolicyListRequiresAdminWithoutRBACMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.GET("/agents/:id/use-access", (&CustomAgentHandler{}).GetAgentUseAccess)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/agents/agent/use-access", nil))
	require.Equal(t, http.StatusForbidden, w.Code)
}

func TestPolicyEndpointRejectsCompatibilityAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Handle(http.MethodGet, "/agents/agent/use-access", (&CustomAgentHandler{}).GetAgentUseAccess)
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 7, Role: types.TenantRoleAdmin})
	ctx = context.WithValue(ctx, types.TenantRoleTrustedContextKey, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/agents/agent/use-access", nil).WithContext(ctx))
	require.Equal(t, http.StatusForbidden, w.Code)
}
