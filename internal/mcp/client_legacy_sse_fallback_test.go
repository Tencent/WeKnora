package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	sdk "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/require"
)

// TestInitializeFallsBackToLegacySSEWhenStreamableHTTPIsRejected covers
// Tencent/WeKnora#1913 with a real legacy server: the same URL answers the
// Streamable HTTP initialize POST with 405 (like the excalidraw-mcp
// container on protocol 2024-11-05) and serves the legacy POST-init SSE
// transport on GET. The client must connect over SSE instead of failing
// with "server returned 4xx for initialize POST, likely a legacy SSE server".
func TestInitializeFallsBackToLegacySSEWhenStreamableHTTPIsRejected(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)

	peer := server.NewMCPServer("legacy-peer", "1")
	peer.AddTool(sdk.NewTool("ping", sdk.WithDescription("legacy SSE tool")),
		func(context.Context, sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return sdk.NewToolResultText("pong"), nil
		})
	sseServer := server.NewSSEServer(peer,
		server.WithSSEEndpoint("/mcp"),
		server.WithMessageEndpoint("/message"),
	)
	httpServer := httptest.NewServer(sseServer)
	t.Cleanup(httpServer.Close)

	manager := NewMCPManager(nil)
	t.Cleanup(manager.Shutdown)
	url := httpServer.URL + "/mcp"
	svc := &types.MCPService{
		ID: "legacy-fallback", Name: "legacy-fallback", Enabled: true, URL: &url,
		TransportType:  types.MCPTransportHTTPStreamable,
		AdvancedConfig: &types.MCPAdvancedConfig{Timeout: 10},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	c, err := manager.GetOrCreateClient(ctx, svc)
	require.NoError(t, err, "Streamable HTTP rejection must fall back to legacy SSE")
	require.True(t, c.IsConnected())
	result, err := c.CallTool(ctx, "ping", map[string]interface{}{}, nil)
	require.NoError(t, err)
	require.Equal(t, "pong", result.Content[0].Text)
}

// TestInitializeReportsLegacyFallbackFailure keeps the failure readable when
// the server rejects Streamable HTTP and there is no legacy SSE transport
// behind the URL either: the error must say the fallback was tried and
// failed instead of only repeating the 4xx.
func TestInitializeReportsLegacyFallbackFailure(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)

	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}))
	t.Cleanup(httpServer.Close)

	manager := NewMCPManager(nil)
	t.Cleanup(manager.Shutdown)
	url := httpServer.URL + "/mcp"
	svc := &types.MCPService{
		ID: "legacy-fallback-fail", Name: "legacy-fallback-fail", Enabled: true, URL: &url,
		TransportType:  types.MCPTransportHTTPStreamable,
		AdvancedConfig: &types.MCPAdvancedConfig{Timeout: 10},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	_, err := manager.GetOrCreateClient(ctx, svc)
	require.Error(t, err)
	require.Contains(t, err.Error(), "legacy SSE fallback")
}
