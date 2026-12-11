package router

import (
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
)

// TestRegisterKBMemberRoutes locks the design §9.1 route table and the
// "API key default-deny" rule: the five member/visibility endpoints must be
// registered on the raw group (no apiKeyRoute/apiKeyGroup declaration), which
// makes middleware.APIKeyRouteAuthorizer reject every X-API-Key caller.
func TestRegisterKBMemberRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	v1 := engine.Group("/api/v1")
	g := &rbacGuards{cfg: &config.Config{}}
	RegisterKBMemberRoutes(v1, &handler.KBMemberHandler{}, g)

	want := map[string]struct{}{
		"GET /api/v1/knowledge-bases/:id/members":             {},
		"POST /api/v1/knowledge-bases/:id/members":            {},
		"PUT /api/v1/knowledge-bases/:id/members/:user_id":    {},
		"DELETE /api/v1/knowledge-bases/:id/members/:user_id": {},
		"PUT /api/v1/knowledge-bases/:id/visibility":          {},
	}
	registered := map[string]struct{}{}
	for _, route := range engine.Routes() {
		registered[route.Method+" "+route.Path] = struct{}{}
	}
	for key := range want {
		_, ok := registered[key]
		require.True(t, ok, "missing route %s (registered: %v)", key, registered)
	}
	require.Len(t, registered, len(want), "RegisterKBMemberRoutes must not register extra routes")

	// Default-deny: no API-key policy was declared for any of these routes.
	for method, paths := range g.ensureAPIKeyAuthorizer().RegisteredRoutes() {
		for _, path := range paths {
			require.NotContains(t, want, method+" "+path,
				"KB member/visibility routes must stay default-denied for API keys")
		}
	}

	// The policies that do exist still resolve to real routes.
	g.assertAPIKeyPoliciesMatchRoutes(engine)
}

// TestRegisterKBMemberRoutesNilHandler is a regression guard: the route
// registration must tolerate a nil handler (the router degrades instead of
// panicking during construction of test engines).
func TestRegisterKBMemberRoutesNilHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	v1 := engine.Group("/api/v1")
	g := &rbacGuards{cfg: &config.Config{}}
	require.NotPanics(t, func() {
		RegisterKBMemberRoutes(v1, nil, g)
	})
	require.Empty(t, engine.Routes())
}
