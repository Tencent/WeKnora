package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type refusingEndpointMove struct {
	updateCapturingMCPServices
}

func (*refusingEndpointMove) UpdateMCPService(context.Context, *types.MCPService, map[string]bool) error {
	return types.ErrMCPOAuthEndpointMove
}

func putMCPServiceAs(t *testing.T, assistant bool, svc *refusingEndpointMove, body string) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	h := &MCPServiceHandler{mcpServiceService: svc}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx := context.Background()
	if assistant {
		ctx = types.WithAuditAgentAction(ctx, types.AuditAgentAction{SessionID: "s1", Operation: "mcp_service.update"})
	}
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPut, "/mcp-services/svc-1", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: "svc-1"}}
	c.Set(types.TenantIDContextKey.String(), uint64(7))
	h.UpdateMCPService(c)
	return c
}

func TestUpdateMCPServiceRejectsOAuthMoveForEveryCaller(t *testing.T) {
	for _, assistant := range []bool{false, true} {
		c := putMCPServiceAs(t, assistant, &refusingEndpointMove{}, `{"transport_type":"http-streamable"}`)
		require.Len(t, c.Errors, 1)
		require.Contains(t, c.Errors[0].Error(), "OAuth")
	}
}
