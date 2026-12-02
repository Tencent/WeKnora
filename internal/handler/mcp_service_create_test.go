package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type createMCPServiceStub struct {
	interfaces.MCPServiceService
	created *types.MCPService
	err     error
}

func (s *createMCPServiceStub) CreateMCPService(_ context.Context, service *types.MCPService) error {
	s.created = service
	return s.err
}

func TestMCPServiceCreateUsesServerOwnershipAndMasksStorageErrors(t *testing.T) {
	service := &createMCPServiceStub{err: errors.New("internal storage diagnostic")}
	router := mcpMutationRouter(service)
	h := &MCPServiceHandler{mcpServiceService: service}
	router.POST("/mcp-services", h.CreateMCPService)

	w := mcpMutationRequest(t, router, http.MethodPost, "/mcp-services",
		`{"name":"Service","transport_type":"sse","id":"operator-id","tenant_id":15,`+
			`"is_builtin":true,"deleted_at":"2026-01-01T00:00:00Z"}`)
	require.Equal(t, http.StatusInternalServerError, w.Code)
	require.Equal(t, "Failed to create MCP service", decodeMCPError(t, w).Error.Message)
	require.NotNil(t, service.created)
	require.Empty(t, service.created.ID, "the repository generates the service ID")
	require.Equal(t, uint64(7), service.created.TenantID)
	require.False(t, service.created.IsBuiltin)
	require.False(t, service.created.DeletedAt.Valid)
}

func TestMCPServiceCreateEnabledDefaultAndExplicitValues(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name    string
		field   string
		enabled bool
	}{
		{name: "omitted", enabled: true},
		{name: "disabled", field: `,"enabled":false`, enabled: false},
		{name: "enabled", field: `,"enabled":true`, enabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &createMCPServiceStub{}
			router := gin.New()
			router.Use(middleware.ErrorHandler(), func(c *gin.Context) {
				c.Set(types.TenantIDContextKey.String(), uint64(7))
				c.Next()
			})
			h := &MCPServiceHandler{mcpServiceService: service}
			router.POST("/mcp-services", h.CreateMCPService)
			body := `{"name":"Service","transport_type":"sse","tenant_id":99,"is_builtin":true,
            "id":"client-id","deleted_at":"2026-01-01T00:00:00Z","auth_config":{"client_id":"client"}` + tc.field + `}`
			request := httptest.NewRequest(http.MethodPost, "/mcp-services", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, request)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.NotNil(t, service.created)
			require.Equal(t, tc.enabled, service.created.Enabled)
			require.Equal(t, uint64(7), service.created.TenantID)
			require.False(t, service.created.IsBuiltin)
			require.Empty(t, service.created.ID)
			require.False(t, service.created.DeletedAt.Valid)
			require.Equal(t, "client", service.created.AuthConfig.ClientID)
		})
	}
}
