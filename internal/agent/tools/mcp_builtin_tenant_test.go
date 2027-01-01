package tools

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/mcp"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	mcpgo "github.com/mark3labs/mcp-go/mcp"
	sdkserver "github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/require"
)

// A run in any workspace (including a shared agent's) connects to a builtin
// OAuth service with the user's token stored under the platform tenant, and
// the #5624 re-list (ReadDirectory) finds it too. A workspace-local service
// still reads the run's workspace only.
func TestBuiltinOAuthServiceUsesThePlatformTenantToken(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	mcpServer := sdkserver.NewMCPServer("test", "1")
	mcpServer.AddTool(mcpgo.NewTool("echo"),
		func(context.Context, mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
			return mcpgo.NewToolResultText("pong"), nil
		})
	server := httptest.NewServer(sdkserver.NewStreamableHTTPServer(mcpServer, sdkserver.WithStateLess(true)))
	t.Cleanup(server.Close)

	newService := func(id string, tenantID uint64, builtin bool) *types.MCPService {
		return &types.MCPService{
			ID:            id,
			TenantID:      tenantID,
			Name:          id,
			Enabled:       true,
			IsBuiltin:     builtin,
			TransportType: types.MCPTransportHTTPStreamable,
			URL:           &server.URL,
			AuthConfig:    &types.MCPAuthConfig{AuthType: types.MCPAuthOAuth},
		}
	}
	builtin := newService("builtin-dcr", 0, true)
	local := newService("svc-local", oauthRetryTestTenant, false)

	alice := types.Principal{Type: types.PrincipalWebUser, ID: "alice"}
	repo := &oauthRetryTestRepo{clients: map[string]*types.MCPOAuthClient{}, tokens: map[string]*types.MCPOAuthToken{}}
	for _, svc := range []*types.MCPService{builtin, local} {
		repo.clients[fmt.Sprintf("%d|%s", 0, svc.ID)] = &types.MCPOAuthClient{
			TenantID: 0, ServiceID: svc.ID, ClientID: "client-1",
		}
		repo.tokens[fmt.Sprintf("%d|%s|%s", 0, alice.StorageID(), svc.ID)] = &types.MCPOAuthToken{
			TenantID: 0, PrincipalType: alice.Type, PrincipalID: alice.ID, ServiceID: svc.ID,
			AccessToken: "access", TokenType: "Bearer", ExpiresAt: time.Now().Add(time.Hour),
		}
	}
	manager := mcp.NewMCPManager(repo)
	t.Cleanup(manager.Shutdown)
	ctx := ctxForOAuthRetryTest(alice) // run in workspace 7

	conn, err := manager.GetOrCreateClient(ctx, builtin)
	require.NoError(t, err)
	require.True(t, conn.IsConnected())

	dir, err := manager.ReadDirectory(ctx, builtin)
	require.NoError(t, err)
	require.Len(t, dir.Tools, 1)
	require.Equal(t, "echo", dir.Tools[0].Name)

	_, err = manager.GetOrCreateClient(ctx, local)
	require.Error(t, err, "a workspace service does not read the platform tenant")
}
