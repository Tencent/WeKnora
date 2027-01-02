package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// TestIMDirectMessagePolicyRoutes verifies that every policy endpoint is
// mounted behind the Admin role guard: an unauthenticated caller is rejected
// before the handler can read or write a policy.
func TestIMDirectMessagePolicyRoutes(t *testing.T) {
	enforce := true
	cfg := &config.Config{Tenant: &config.TenantConfig{EnableRBAC: &enforce}}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&types.IMDirectMessagePolicy{}); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	g := &rbacGuards{cfg: cfg, apiKeyAuthorizer: middleware.NewAPIKeyRouteAuthorizer()}
	api := r.Group("/api/v1", g.apiKeyAuthorizer.Middleware())
	RegisterIMDirectMessagePolicyRoutes(
		api, handler.NewIMDirectMessagePolicyHandler(repository.NewIMDirectMessagePolicyRepository(db)), g,
	)

	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		recorder := httptest.NewRecorder()
		r.ServeHTTP(recorder, httptest.NewRequest(method, "/api/v1/im-direct-message-policies", nil))
		if recorder.Code != http.StatusForbidden && recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s without admin identity returned %d, want 401/403; body=%s",
				method, recorder.Code, recorder.Body.String())
		}
	}
}
