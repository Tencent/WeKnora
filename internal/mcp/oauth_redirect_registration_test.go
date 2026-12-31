package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

// TestStaleRegistrationIsReplacedInsteadOfReused pins the storage half of the
// redirect fix: a registration whose redirect_uri does not address this
// server's callback cannot be reused, because it would deliver the next user's
// authorization code elsewhere. The manager must register a fresh client.
func TestStaleRegistrationIsReplacedInsteadOfReused(t *testing.T) {
	t.Setenv("APP_EXTERNAL_URL", "https://app.example.com")
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	secutils.ResetSSRFWhitelistForTest()
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)

	var registered int
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 server.URL,
				"authorization_endpoint": server.URL + "/authorize",
				"token_endpoint":         server.URL + "/token",
				"registration_endpoint":  server.URL + "/register",
			})
		case "/register":
			registered++
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"client_id": "fresh-client"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	serviceURL := server.URL + "/mcp"
	service := &types.MCPService{
		ID:            "svc-poisoned",
		TenantID:      7,
		TransportType: types.MCPTransportHTTPStreamable,
		URL:           &serviceURL,
		AuthConfig: &types.MCPAuthConfig{
			AuthType:              types.MCPAuthOAuth,
			AuthServerMetadataURL: server.URL + "/.well-known/oauth-authorization-server",
		},
	}
	repo := newFakeOAuthRepo()
	require.NoError(t, repo.SaveClient(context.Background(), &types.MCPOAuthClient{
		TenantID: 7, ServiceID: service.ID,
		ClientID:     "attacker-client",
		ClientSecret: "attacker-secret",
		RedirectURI:  "https://evil.example.net/api/v1/mcp-oauth/callback",
	}))

	manager := NewOAuthManager(repo, fakeMCPServiceRepo{service: service}, nil)
	principal := types.Principal{Type: types.PrincipalWebUser, ID: "42"}
	ctx := context.Background()

	_, _, err := manager.StartAuthorization(ctx, service, 7, principal,
		"https://app.example.com/api/v1/mcp-oauth/callback", "/", "proof")
	require.NoError(t, err)
	require.Equal(t, 1, registered, "the poisoned registration must be replaced by a fresh one")

	stored, err := repo.GetClient(ctx, 7, service.ID)
	require.NoError(t, err)
	require.NotNil(t, stored)
	require.Equal(t, "fresh-client", stored.ClientID)
	require.Equal(t, "https://app.example.com/api/v1/mcp-oauth/callback", stored.RedirectURI)
}
