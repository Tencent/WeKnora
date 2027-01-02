package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/mark3labs/mcp-go/client/transport"
	sdk "github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

func newTestStreamableClient(t *testing.T, svc *types.MCPService) MCPClient {
	t.Helper()
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	c, err := NewMCPClient(&ClientConfig{Service: svc})
	require.NoError(t, err)
	require.NoError(t, c.Connect(context.Background()))
	t.Cleanup(func() { _ = c.Disconnect() })
	return c
}

func TestStreamableHTTPInitializeErrorPreservesStatusAndRedactsSecrets(t *testing.T) {
	t.Run("403 forbidden redacts echoed API key and avoids legacy SSE claim", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			body := `{"error":"forbidden for key Bearer sk-super-secret-999 and raw sk-super-secret-999"}`
			_, _ = w.Write([]byte(body))
		}))
		defer srv.Close()

		c := newTestStreamableClient(t, &types.MCPService{
			ID: "svc-403", Name: "svc-403", URL: &srv.URL,
			TransportType: types.MCPTransportHTTPStreamable,
			AuthConfig: &types.MCPAuthConfig{
				AuthType:     types.MCPAuthAPIKey,
				APIKeyHeader: "Authorization",
				APIKey:       "Bearer sk-super-secret-999",
			},
		})
		_, err := c.Initialize(context.Background())
		require.Error(t, err)
		require.ErrorIs(t, err, transport.ErrLegacySSEServer)
		require.Contains(t, err.Error(), "HTTP 403 Forbidden")
		require.Contains(t, err.Error(), "[REDACTED]")
		require.NotContains(t, err.Error(), "sk-super-secret-999")
		require.NotContains(t, err.Error(), "legacy SSE")
	})

	t.Run("404 not found captures status and body before SDK closes stream", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"detail":"unknown route /mcp"}`))
		}))
		defer srv.Close()

		c := newTestStreamableClient(t, &types.MCPService{
			ID: "svc-404", Name: "svc-404", URL: &srv.URL,
			TransportType: types.MCPTransportHTTPStreamable,
		})
		_, err := c.Initialize(context.Background())
		require.Error(t, err)
		require.ErrorIs(t, err, transport.ErrLegacySSEServer)
		require.Contains(t, err.Error(), "HTTP 404 Not Found")
		require.Contains(t, err.Error(), "unknown route /mcp")
	})
}

func TestStreamableHTTPInitializeRedirectAndUnauthorizedDiagnostics(t *testing.T) {
	t.Run("302 redirect turning POST into GET reports redirect and final method", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/mcp" {
				http.Redirect(w, r, "/mcp/", http.StatusFound)
				return
			}
			w.WriteHeader(http.StatusMethodNotAllowed)
			_, _ = w.Write([]byte("POST required"))
		}))
		defer srv.Close()

		u := srv.URL + "/mcp"
		c := newTestStreamableClient(t, &types.MCPService{
			ID: "svc-redir", Name: "svc-redir", URL: &u,
			TransportType: types.MCPTransportHTTPStreamable,
		})
		_, err := c.Initialize(context.Background())
		require.Error(t, err)
		require.ErrorIs(t, err, transport.ErrLegacySSEServer)
		require.Contains(t, err.Error(), "HTTP 405 Method Not Allowed")
		require.Contains(t, err.Error(), "after redirect; final method GET")
		require.Contains(t, err.Error(), "POST required")
		require.NotContains(t, err.Error(), "legacy SSE")
	})

	t.Run("bare 401 includes status and redacted body without misdirecting to OAuth", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"bad token Bearer tok-abc-123"}`))
		}))
		defer srv.Close()

		c := newTestStreamableClient(t, &types.MCPService{
			ID: "svc-401", Name: "svc-401", URL: &srv.URL,
			TransportType: types.MCPTransportHTTPStreamable,
			AuthConfig:    &types.MCPAuthConfig{AuthType: types.MCPAuthBearer, Token: "tok-abc-123"},
		})
		_, err := c.Initialize(context.Background())
		require.Error(t, err)
		require.ErrorIs(t, err, transport.ErrAuthorizationRequired)
		var oauthErr *OAuthRequiredError
		require.False(t, errors.As(err, &oauthErr))
		require.Contains(t, err.Error(), "HTTP 401 Unauthorized")
		require.NotContains(t, err.Error(), "tok-abc-123")
		require.Contains(t, err.Error(), "[REDACTED]")
	})
}

func TestStreamableHTTPInitializeOAuthAndIsolationDiagnostics(t *testing.T) {
	t.Run("401 with RFC 9728 metadata still surfaces OAuthRequiredError", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			authHeader := `Bearer resource_metadata=` +
				`"https://auth.example.com/.well-known/oauth-protected-resource"`
			w.Header().Set("WWW-Authenticate", authHeader)
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()

		c := newTestStreamableClient(t, &types.MCPService{
			ID: "svc-oauth", Name: "svc-oauth", URL: &srv.URL,
			TransportType: types.MCPTransportHTTPStreamable,
		})
		_, err := c.Initialize(context.Background())
		var oauthErr *OAuthRequiredError
		require.ErrorAs(t, err, &oauthErr)
		require.Equal(t, "https://auth.example.com/.well-known/oauth-protected-resource", oauthErr.MetadataURL)
	})

	t.Run("discover 4xx does not pollute initialize diagnostic and body is sanitized", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Method string `json:"method"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Method == string(sdk.MethodServerDiscover) {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte("discover-404"))
				return
			}
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("line1\nline2\r\n" + strings.Repeat("x", 1000)))
		}))
		defer srv.Close()

		c := newTestStreamableClient(t, &types.MCPService{
			ID: "svc-iso", Name: "svc-iso", URL: &srv.URL,
			TransportType: types.MCPTransportHTTPStreamable,
		})
		_, err := c.Initialize(context.Background())
		require.Error(t, err)
		require.Contains(t, err.Error(), "HTTP 403 Forbidden")
		require.NotContains(t, err.Error(), "discover-404")
		require.NotContains(t, err.Error(), "\n")
		require.NotContains(t, err.Error(), "\r")
		require.Less(t, len(err.Error()), 400)
	})
}

func TestStreamableHTTPInitializeFallsBackToOlderProtocolVersion(t *testing.T) {
	var mu sync.Mutex
	var attemptedVersions []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				ProtocolVersion string `json:"protocolVersion"`
			} `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		if r.Header.Get("Authorization") != "Bearer valid-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch req.Method {
		case string(sdk.MethodServerDiscover):
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"unsupported method"}`))
		case string(sdk.MethodInitialize):
			mu.Lock()
			attemptedVersions = append(attemptedVersions, req.Params.ProtocolVersion)
			mu.Unlock()
			if req.Params.ProtocolVersion != sdk.ProtocolVersion20250326 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				body := `{"jsonrpc":"2.0","error":{"code":-32600,"message":"unsupported protocolVersion"}}`
				_, _ = w.Write([]byte(body))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Mcp-Session-Id", "sess-2025")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{
					"protocolVersion": sdk.ProtocolVersion20250326,
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "strict-2025-03-26", "version": "1.0"},
				},
			})
		case string(sdk.MethodNotificationInitialized):
			require.Equal(t, "sess-2025", r.Header.Get("Mcp-Session-Id"))
			require.Equal(t, sdk.ProtocolVersion20250326, r.Header.Get("Mcp-Protocol-Version"))
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			require.Equal(t, "sess-2025", r.Header.Get("Mcp-Session-Id"))
			require.Equal(t, sdk.ProtocolVersion20250326, r.Header.Get("Mcp-Protocol-Version"))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{
					"tools": []map[string]any{{"name": "ping", "inputSchema": map[string]any{"type": "object"}}},
				},
			})
		}
	}))
	defer srv.Close()

	c := newTestStreamableClient(t, &types.MCPService{
		ID: "svc-strict", Name: "svc-strict", URL: &srv.URL,
		TransportType: types.MCPTransportHTTPStreamable,
		AuthConfig: &types.MCPAuthConfig{
			AuthType: types.MCPAuthAPIKey, APIKeyHeader: "Authorization", APIKey: "Bearer valid-key",
		},
		AdvancedConfig: &types.MCPAdvancedConfig{Timeout: 3},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res, err := c.Initialize(ctx)
	require.NoError(t, err)
	require.Equal(t, sdk.ProtocolVersion20250326, res.ProtocolVersion)
	tools, err := c.ListTools(ctx)
	require.NoError(t, err)
	require.Len(t, tools, 1)
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{
		sdk.ProtocolVersion20251125, sdk.ProtocolVersion20250618, sdk.ProtocolVersion20250326,
	}, attemptedVersions)
}

func TestStreamableHTTPInitialize400DiagnosticPreservedAndHeaderDeduplication(t *testing.T) {
	t.Run("non-protocol 400 preserves original HTTP status and JSON-RPC message", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":-32600,"message":"missing X-Tenant-Id"}}`))
		}))
		defer srv.Close()

		c := newTestStreamableClient(t, &types.MCPService{
			ID: "svc-400", Name: "svc-400", URL: &srv.URL,
			TransportType: types.MCPTransportHTTPStreamable,
		})
		_, err := c.Initialize(context.Background())
		require.Error(t, err)
		require.ErrorIs(t, err, transport.ErrLegacySSEServer)
		require.Contains(t, err.Error(), "HTTP 400 Bad Request")
		require.Contains(t, err.Error(), "jsonrpc error -32600: missing X-Tenant-Id")
		require.NotContains(t, err.Error(), "legacy SSE")
	})

	t.Run("case-insensitive duplicate headers resolve deterministically to auth config", func(t *testing.T) {
		for range 10 {
			var gotAuth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAuth = r.Header.Get("Authorization")
				w.WriteHeader(http.StatusForbidden)
			}))
			c := newTestStreamableClient(t, &types.MCPService{
				ID: "svc-hdr", Name: "svc-hdr", URL: &srv.URL,
				TransportType: types.MCPTransportHTTPStreamable,
				Headers:       types.MCPHeaders{"authorization": "Bearer stale-value"},
				AuthConfig: &types.MCPAuthConfig{
					AuthType:     types.MCPAuthAPIKey,
					APIKeyHeader: "Authorization",
					APIKey:       "Bearer fresh-value",
				},
			})
			_, _ = c.Initialize(context.Background())
			srv.Close()
			require.Equal(t, "Bearer fresh-value", gotAuth)
		}
	})

	t.Run("runtime sent secret is redacted without corrupting short non-secret text", func(t *testing.T) {
		failure := &initHTTPFailure{
			StatusCode:  http.StatusForbidden,
			Method:      http.MethodPost,
			Body:        []byte(`{"error":"rejected raw oauth-access-xyz789 in error 1"}`),
			SentSecrets: []string{"Bearer oauth-access-xyz789", "1"},
		}
		err := enrichInitializeError(transport.ErrLegacySSEServer, &types.MCPService{}, failure)
		require.ErrorIs(t, err, transport.ErrLegacySSEServer)
		require.Contains(t, err.Error(), "rejected raw [REDACTED] in error 1")
		require.NotContains(t, err.Error(), "oauth-access-xyz789")
	})
}
