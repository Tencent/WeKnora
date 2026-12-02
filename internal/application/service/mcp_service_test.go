package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/mcp"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	sdkserver "github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeMCPRepo is a minimal in-memory implementation of
// interfaces.MCPServiceRepository for testing the service-layer logic
// without depending on the database.
type fakeMCPRepo struct {
	store map[string]*types.MCPService
}

func newFakeMCPRepo() *fakeMCPRepo {
	return &fakeMCPRepo{store: make(map[string]*types.MCPService)}
}

func (r *fakeMCPRepo) Create(_ context.Context, s *types.MCPService) error {
	r.store[s.ID] = cloneService(s)
	return nil
}

func (r *fakeMCPRepo) GetByID(_ context.Context, _ uint64, id string) (*types.MCPService, error) {
	s, ok := r.store[id]
	if !ok {
		return nil, nil
	}
	// Return a copy so service-layer mutations don't leak back into the
	// store, mirroring how GORM returns a fresh struct per query.
	return cloneService(s), nil
}

func cloneService(s *types.MCPService) *types.MCPService {
	cp := *s
	if s.AuthConfig != nil {
		ac := *s.AuthConfig
		if s.AuthConfig.CustomHeaders != nil {
			ac.CustomHeaders = make(map[string]string, len(s.AuthConfig.CustomHeaders))
			for k, v := range s.AuthConfig.CustomHeaders {
				ac.CustomHeaders[k] = v
			}
		}
		cp.AuthConfig = &ac
	}
	if s.AdvancedConfig != nil {
		adv := *s.AdvancedConfig
		cp.AdvancedConfig = &adv
	}
	return &cp
}

func (r *fakeMCPRepo) List(_ context.Context, _ uint64) ([]*types.MCPService, error) {
	out := make([]*types.MCPService, 0, len(r.store))
	for _, s := range r.store {
		out = append(out, cloneService(s))
	}
	return out, nil
}

func (r *fakeMCPRepo) ListEnabled(ctx context.Context, tenantID uint64) ([]*types.MCPService, error) {
	return r.List(ctx, tenantID)
}

func (r *fakeMCPRepo) ListByIDs(_ context.Context, _ uint64, ids []string) ([]*types.MCPService, error) {
	out := make([]*types.MCPService, 0, len(ids))
	for _, id := range ids {
		if s, ok := r.store[id]; ok {
			out = append(out, cloneService(s))
		}
	}
	return out, nil
}

func (r *fakeMCPRepo) Update(_ context.Context, s *types.MCPService) error {
	r.store[s.ID] = cloneService(s)
	return nil
}

func (r *fakeMCPRepo) Delete(_ context.Context, _ uint64, id string) error {
	delete(r.store, id)
	return nil
}

func seedService(t *testing.T, repo *fakeMCPRepo, apiKey, token string) string {
	t.Helper()
	s := &types.MCPService{
		ID:            "svc-test",
		TenantID:      1,
		Name:          "test",
		Enabled:       true,
		TransportType: types.MCPTransportSSE,
		AuthConfig: &types.MCPAuthConfig{
			APIKey: apiKey,
			Token:  token,
		},
	}
	require.NoError(t, repo.Create(context.Background(), s))
	return s.ID
}

// newTestService wires up a mcpServiceService with a fresh fake repo and a
// real (empty) MCPManager. CloseClient on an empty manager is a no-op.
func newTestService() (*mcpServiceService, *fakeMCPRepo) {
	repo := newFakeMCPRepo()
	svc := &mcpServiceService{
		mcpServiceRepo: repo,
		mcpManager:     mcp.NewMCPManager(nil),
		oauthRepo:      nil,
	}
	return svc, repo
}

func TestTestMCPService_ListingCapabilityCompatibility(t *testing.T) {
	tests := []struct {
		name        string
		tools       bool
		resources   bool
		failMethod  string
		listMethod  string
		wantSuccess bool
	}{
		{name: "tool list fails", tools: true, failMethod: "tools/list"},
		{name: "resource list fails", resources: true, failMethod: "resources/list"},
		{name: "resource-only server", resources: true, failMethod: "tools/list", wantSuccess: true},
		{name: "tool-only server", tools: true, failMethod: "resources/list", wantSuccess: true},
		{name: "tools without advertised capability", listMethod: "tools/list", wantSuccess: true},
		{name: "resources without advertised capability", listMethod: "resources/list", wantSuccess: true},
		{name: "advertised empty lists", tools: true, resources: true, wantSuccess: true},
		{name: "no advertised capabilities", failMethod: "tools/list", wantSuccess: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			utils.SetSSRFWhitelistFromRaw("127.0.0.1")
			t.Cleanup(utils.ResetSSRFWhitelistForTest)

			var options []sdkserver.ServerOption
			if tt.tools {
				options = append(options, sdkserver.WithToolCapabilities(false))
			}
			if tt.resources {
				options = append(options, sdkserver.WithResourceCapabilities(false, false))
			}
			mcpServer := sdkserver.NewMCPServer("test", "1", options...)
			upstream := sdkserver.NewStreamableHTTPServer(mcpServer, sdkserver.WithStateLess(true))
			requests := map[string]bool{}
			var requestsMu sync.Mutex
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				var request struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				require.NoError(t, json.Unmarshal(body, &request))
				requestsMu.Lock()
				requests[request.Method] = true
				requestsMu.Unlock()
				if request.Method == tt.failMethod {
					w.Header().Set("Content-Type", "application/json")
					errBody := `{"jsonrpc":"2.0","id":` + string(request.ID) +
						`,"error":{"code":-32603,"message":"directory unavailable"}}`
					_, _ = w.Write([]byte(errBody))
					return
				}
				if request.Method == tt.listMethod {
					w.Header().Set("Content-Type", "application/json")
					result := `{"tools":[{"name":"test_tool","inputSchema":{"type":"object"}}]}`
					if request.Method == "resources/list" {
						result = `{"resources":[{"uri":"test://resource","name":"test_resource"}]}`
					}
					_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(request.ID) + `,"result":` + result + `}`))
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				upstream.ServeHTTP(w, r)
			}))
			t.Cleanup(server.Close)

			svc, repo := newTestService()
			url := server.URL
			repo.store["svc"] = &types.MCPService{
				ID: "svc", TenantID: 1, Name: "test", URL: &url,
				TransportType: types.MCPTransportHTTPStreamable,
			}
			result, err := svc.TestMCPService(context.Background(), 1, "svc")
			require.NoError(t, err)
			require.NotNil(t, result)
			assert.Equal(t, tt.wantSuccess, result.Success)
			if !tt.wantSuccess {
				assert.Contains(t, result.Message, "Failed to list")
				assert.NotContains(t, result.Message, "directory unavailable")
			}
			if tt.listMethod == "tools/list" {
				require.Len(t, result.Tools, 1)
				assert.Equal(t, "test_tool", result.Tools[0].Name)
			} else {
				assert.Empty(t, result.Tools)
			}
			if tt.listMethod == "resources/list" {
				require.Len(t, result.Resources, 1)
				assert.Equal(t, "test://resource", result.Resources[0].URI)
			} else {
				assert.Empty(t, result.Resources)
			}
			requestsMu.Lock()
			defer requestsMu.Unlock()
			assert.True(t, requests["tools/list"])
			assert.Equal(t, !tt.tools || tt.failMethod != "tools/list", requests["resources/list"])
		})
	}
}

func TestMCPConnectionReportsSanitizedAuthenticationFailures(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	for _, tc := range []struct {
		name, challenge, body, message string
		status                         int
		oauth                          bool
	}{
		{
			name:    "invalid bearer",
			body:    `{"error":"invalid_token","error_description":"private upstream diagnostic"}`,
			message: "configured credentials",
			status:  http.StatusBadRequest,
		},
		{"plain invalid bearer", "", "invalid_token\n", "configured credentials", 400, false},
		{"bare unauthorized", "", "", "configured credentials", 401, false},
		{
			name:      "protected resource",
			challenge: `Bearer resource_metadata="https://example.org/.well-known/oauth-protected-resource"`,
			message:   "requires OAuth authorization",
			status:    http.StatusUnauthorized,
			oauth:     true,
		},
		{
			name:    "unrelated bad request",
			body:    `{"error":"unsupported","message":"private upstream diagnostic"}`,
			message: "Check the MCP service configuration",
			status:  http.StatusBadRequest,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.challenge != "" {
					w.Header().Set("WWW-Authenticate", tc.challenge)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(upstream.Close)
			svc, repo := newTestService()
			t.Cleanup(svc.mcpManager.Shutdown)
			ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(1))
			service := &types.MCPService{
				ID: "svc", TenantID: 1, Name: "Test", Enabled: true, URL: &upstream.URL,
				TransportType: types.MCPTransportHTTPStreamable,
				AuthConfig:    &types.MCPAuthConfig{AuthType: types.MCPAuthBearer, Token: "dummy"},
			}
			require.NoError(t, repo.Create(ctx, service))

			result, err := svc.TestMCPService(ctx, 1, service.ID)
			require.NoError(t, err)
			require.False(t, result.Success)
			require.Equal(t, tc.oauth, result.OAuthRequired)
			require.Contains(t, result.Message, tc.message)
			require.NotContains(t, result.Message, "private upstream diagnostic")
			require.NotContains(t, result.Message, "legacy SSE")

			_, err = svc.GetMCPServiceTools(ctx, 1, service.ID)
			require.Error(t, err)
			message, oauthRequired := mcp.ConnectionAuthFailure(err)
			if tc.name == "unrelated bad request" {
				require.Empty(t, message)
			} else {
				require.Equal(t, result.Message, message)
				require.Equal(t, tc.oauth, oauthRequired)
			}
		})
	}
}

func TestUpdateMCPService_RespectsScalarFieldPresence(t *testing.T) {
	tests := []struct {
		name            string
		update          *types.MCPService
		updateFields    map[string]bool
		wantName        string
		wantDescription string
		wantEnabled     bool
	}{
		{
			name:            "description only",
			update:          &types.MCPService{Description: "after"},
			updateFields:    map[string]bool{"description": true},
			wantName:        "test",
			wantDescription: "after",
			wantEnabled:     true,
		},
		{
			name:            "name only",
			update:          &types.MCPService{Name: "renamed"},
			updateFields:    map[string]bool{"name": true},
			wantName:        "renamed",
			wantDescription: "before",
			wantEnabled:     true,
		},
		{
			name:            "explicit empty description",
			update:          &types.MCPService{Description: ""},
			updateFields:    map[string]bool{"description": true},
			wantName:        "test",
			wantDescription: "",
			wantEnabled:     true,
		},
		{
			name:            "explicit disable",
			update:          &types.MCPService{Enabled: false},
			updateFields:    map[string]bool{"enabled": true},
			wantName:        "test",
			wantDescription: "before",
			wantEnabled:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			svc, repo := newTestService()
			id := seedService(t, repo, "stored-api", "stored-token")
			repo.store[id].Description = "before"

			tt.update.ID = id
			tt.update.TenantID = 1
			require.NoError(t, svc.UpdateMCPService(ctx, tt.update, tt.updateFields))

			got := repo.store[id]
			assert.Equal(t, tt.wantName, got.Name)
			assert.Equal(t, tt.wantDescription, got.Description)
			assert.Equal(t, tt.wantEnabled, got.Enabled)
		})
	}
}

func TestUpdateMCPService_AppliesNonScalarUpdateWithoutName(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "stored-token")
	// Use resolvable example.com paths: subdomains like before.example.com fail
	// SSRF DNS checks because they do not resolve to a public IP.
	beforeURL := "https://example.com/before"
	repo.store[id].Description = "before"
	repo.store[id].URL = &beforeURL

	afterURL := "https://example.com/after"
	update := &types.MCPService{
		ID:       id,
		TenantID: 1,
		URL:      &afterURL,
	}
	require.NoError(t, svc.UpdateMCPService(ctx, update, nil))

	got := repo.store[id]
	require.NotNil(t, got.URL)
	assert.Empty(t, got.AuthConfig.APIKey)
	assert.Empty(t, got.AuthConfig.Token)
	assert.Equal(t, afterURL, *got.URL)
	assert.Equal(t, "test", got.Name)
	assert.Equal(t, "before", got.Description)
	assert.True(t, got.Enabled)
}

// ---- UpdateMCPService: must not touch APIKey/Token even when caller sends them ----

// The handler now strips api_key/token from the main PUT body, but defense
// in depth: if a future caller (CLI / test / misconfigured proxy) still
// passes auth_config with secret fields, UpdateMCPService must NOT clobber
// the stored credentials. Credentials live behind the dedicated subresource.
func TestUpdateMCPService_DoesNotTouchSecretsEvenIfPassed(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "stored-token")

	upd := &types.MCPService{
		ID:            id,
		TenantID:      1,
		Name:          "renamed",
		Enabled:       true,
		TransportType: types.MCPTransportSSE,
		// Hostile body: tries to overwrite both secrets via main PUT.
		AuthConfig: &types.MCPAuthConfig{
			APIKey: "should-not-overwrite",
			Token:  "should-not-overwrite-either",
		},
	}
	require.NoError(t, svc.UpdateMCPService(ctx, upd, map[string]bool{
		"name":    true,
		"enabled": true,
	}))

	got := repo.store[id]
	assert.Equal(t, "stored-api", got.AuthConfig.APIKey,
		"main PUT must not overwrite stored APIKey under any circumstance")
	assert.Equal(t, "stored-token", got.AuthConfig.Token,
		"main PUT must not overwrite stored Token under any circumstance")
	assert.Equal(t, "renamed", got.Name, "non-secret field updates still apply")
}

func TestUpdateMCPService_DropSecretsClearsCredentialsAndHeaders(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "stored-token")
	repo.store[id].AuthConfig.CustomHeaders = map[string]string{"Authorization": "Bearer x"}
	repo.store[id].Headers = types.MCPHeaders{"X-Secret": "y"}

	upd := &types.MCPService{ID: id, TenantID: 1, TransportType: types.MCPTransportHTTPStreamable}
	require.NoError(t, svc.UpdateMCPService(ctx, upd, nil))

	got := repo.store[id]
	assert.Equal(t, types.MCPTransportHTTPStreamable, got.TransportType)
	assert.Empty(t, got.AuthConfig.APIKey)
	assert.Empty(t, got.AuthConfig.Token)
	assert.Empty(t, got.AuthConfig.CustomHeaders)
	assert.Empty(t, got.Headers)
}

func TestUpdateMCPService_EndpointCredentialBoundaries(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "stored-token")
	original := "https://example.com/original"
	other := "https://example.com/other"
	repo.store[id].URL = &original
	upd := &types.MCPService{ID: id, TenantID: 1, URL: &original}
	require.NoError(t, svc.UpdateMCPService(ctx, upd, nil))
	require.Equal(t, "stored-api", repo.store[id].AuthConfig.APIKey)
	require.Equal(t, "stored-token", repo.store[id].AuthConfig.Token)
	repo.store[id].AuthConfig.AuthType = types.MCPAuthOAuth
	upd.URL = &other
	upd.AuthConfig = &types.MCPAuthConfig{AuthType: types.MCPAuthNone}
	err := svc.UpdateMCPService(ctx, upd, map[string]bool{"auth_type": true})
	require.ErrorIs(t, err, types.ErrMCPOAuthEndpointMove)
	require.Equal(t, original, *repo.store[id].URL)
	require.True(t, repo.store[id].AuthConfig.IsOAuth())
	repo.store[id].AuthConfig.AuthType = types.MCPAuthNone
	repo.store[id].AuthConfig.ClientSecret = "stored-client-secret"
	require.ErrorIs(t, svc.UpdateMCPService(ctx, upd, nil), types.ErrMCPOAuthEndpointMove)
}

func TestUpdateMCPService_CustomHeadersPreserveOnNil(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "stored-token")
	repo.store[id].AuthConfig.CustomHeaders = map[string]string{"X-Tenant": "acme"}

	upd := &types.MCPService{
		ID:            id,
		TenantID:      1,
		Name:          "test",
		Enabled:       true,
		TransportType: types.MCPTransportSSE,
		// AuthConfig present but CustomHeaders nil → preserve.
		AuthConfig: &types.MCPAuthConfig{},
	}
	require.NoError(t, svc.UpdateMCPService(ctx, upd, nil))

	got := repo.store[id]
	assert.Equal(t, "acme", got.AuthConfig.CustomHeaders["X-Tenant"],
		"nil CustomHeaders in request must preserve existing headers")
}

func TestUpdateMCPService_CustomHeadersReplaceOnNonNil(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "stored-token")
	repo.store[id].AuthConfig.CustomHeaders = map[string]string{"X-Tenant": "acme"}

	upd := &types.MCPService{
		ID:            id,
		TenantID:      1,
		Name:          "test",
		Enabled:       true,
		TransportType: types.MCPTransportSSE,
		AuthConfig: &types.MCPAuthConfig{
			CustomHeaders: map[string]string{"X-Replaced": "yes"},
		},
	}
	require.NoError(t, svc.UpdateMCPService(ctx, upd, nil))

	got := repo.store[id]
	assert.Equal(t, map[string]string{"X-Replaced": "yes"}, got.AuthConfig.CustomHeaders,
		"non-nil CustomHeaders must replace the stored map")
}

// ---- UpdateMCPCredentials: write path ----

func TestUpdateMCPCredentials_WritesAPIKey(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "", "")

	newKey := "fresh-api-key"
	got, err := svc.UpdateMCPCredentials(ctx, 1, id, &newKey, nil, nil)
	require.NoError(t, err)
	require.NotNil(t, got.AuthConfig)
	assert.Equal(t, "fresh-api-key", got.AuthConfig.APIKey)
	assert.Empty(t, got.AuthConfig.Token, "untouched field stays untouched")

	stored := repo.store[id]
	assert.Equal(t, "fresh-api-key", stored.AuthConfig.APIKey, "persisted")
}

func TestUpdateMCPCredentials_NilPointerIsNoop(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "stored-token")

	got, err := svc.UpdateMCPCredentials(ctx, 1, id, nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, "stored-api", got.AuthConfig.APIKey)
	assert.Equal(t, "stored-token", got.AuthConfig.Token)
}

func TestUpdateMCPCredentials_EmptyStringIsNoop(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "stored-token")

	empty := ""
	got, err := svc.UpdateMCPCredentials(ctx, 1, id, &empty, &empty, nil)
	require.NoError(t, err)
	assert.Equal(t, "stored-api", got.AuthConfig.APIKey,
		"empty string is treated as no-op; clearing goes through ClearMCPCredential")
	assert.Equal(t, "stored-token", got.AuthConfig.Token)
}

func TestUpdateMCPCredentials_ReplacesExisting(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "old-api", "old-token")

	newKey, newTok := "new-api", "new-tok"
	got, err := svc.UpdateMCPCredentials(ctx, 1, id, &newKey, &newTok, nil)
	require.NoError(t, err)
	assert.Equal(t, "new-api", got.AuthConfig.APIKey)
	assert.Equal(t, "new-tok", got.AuthConfig.Token)
}

func TestUpdateMCPCredentials_RejectsBuiltin(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "")
	repo.store[id].IsBuiltin = true

	newKey := "anything"
	for _, key := range []*string{nil, &newKey} {
		_, err := svc.UpdateMCPCredentials(ctx, 1, id, key, nil, nil)
		require.ErrorIs(t, err, types.ErrMCPServiceBuiltin)
	}
	require.Equal(t, "stored-api", repo.store[id].AuthConfig.APIKey)
}

func TestUpdateMCPCredentials_ServiceNotFound(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTestService()
	newKey := "x"
	_, err := svc.UpdateMCPCredentials(ctx, 1, "nope", &newKey, nil, nil)
	require.ErrorIs(t, err, types.ErrMCPServiceNotFound)
}

// ---- ClearMCPCredential ----

func TestClearMCPCredential_ClearsAPIKey(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "stored-token")

	require.NoError(t, svc.ClearMCPCredential(ctx, 1, id, "api_key"))
	stored := repo.store[id]
	assert.Empty(t, stored.AuthConfig.APIKey)
	assert.Equal(t, "stored-token", stored.AuthConfig.Token, "other field untouched")
}

func TestClearMCPCredential_ClearsToken(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "stored-token")

	require.NoError(t, svc.ClearMCPCredential(ctx, 1, id, "token"))
	stored := repo.store[id]
	assert.Equal(t, "stored-api", stored.AuthConfig.APIKey)
	assert.Empty(t, stored.AuthConfig.Token)
}

func TestClearMCPCredential_IdempotentOnEmpty(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "") // token already empty

	require.NoError(t, svc.ClearMCPCredential(ctx, 1, id, "token"),
		"clearing already-empty field must not error")
	stored := repo.store[id]
	assert.Equal(t, "stored-api", stored.AuthConfig.APIKey)
	assert.Empty(t, stored.AuthConfig.Token)
}

func TestClearMCPCredential_UnknownFieldErrors(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "")

	err := svc.ClearMCPCredential(ctx, 1, id, "bogus")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown")
}

func TestClearMCPCredential_RejectsBuiltin(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "")
	repo.store[id].IsBuiltin = true

	err := svc.ClearMCPCredential(ctx, 1, id, "api_key")
	require.ErrorIs(t, err, types.ErrMCPServiceBuiltin)
	require.Equal(t, "stored-api", repo.store[id].AuthConfig.APIKey)
}

// ---- Service-layer Get/List: returns RAW entity (DTO handles redaction) ----

// After the credential-subresource refactor, the service-layer Get/List
// return the entity unmodified. Handlers MUST convert via
// dto.NewMCPServiceResponse, but the credentials handler depends on the
// unredacted form to derive metadata (configured: bool).
func TestGetMCPServiceByID_ReturnsRawCredentials(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "real-api", "real-token")

	got, err := svc.GetMCPServiceByID(ctx, 1, id)
	require.NoError(t, err)
	require.NotNil(t, got.AuthConfig)
	assert.Equal(t, "real-api", got.AuthConfig.APIKey,
		"service layer returns raw credentials; redaction is the DTO's job")
	assert.Equal(t, "real-token", got.AuthConfig.Token)
}

func TestListMCPServices_ReturnsRawCredentials(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	seedService(t, repo, "real-api", "real-token")

	got, err := svc.ListMCPServices(ctx, 1)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "real-api", got[0].AuthConfig.APIKey)
	assert.Equal(t, "real-token", got[0].AuthConfig.Token)
}

// ---- Pre-registered OAuth client ----

func TestUpdateMCPService_ClientIDNeedsAnExplicitField(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "", "")
	repo.store[id].AuthConfig.ClientID = "pre-registered"

	// A PUT that does not send client_id keeps it.
	require.NoError(t, svc.UpdateMCPService(ctx, &types.MCPService{
		ID: id, TenantID: 1, AuthConfig: &types.MCPAuthConfig{},
	}, map[string]bool{}))
	assert.Equal(t, "pre-registered", repo.store[id].AuthConfig.ClientID)

	// Sending an empty client_id returns the service to dynamic registration.
	require.NoError(t, svc.UpdateMCPService(ctx, &types.MCPService{
		ID: id, TenantID: 1, AuthConfig: &types.MCPAuthConfig{},
	}, map[string]bool{"client_id": true}))
	assert.Empty(t, repo.store[id].AuthConfig.ClientID)

	require.NoError(t, svc.UpdateMCPService(ctx, &types.MCPService{
		ID: id, TenantID: 1, AuthConfig: &types.MCPAuthConfig{ClientID: "another", ClientSecret: "ignored"},
	}, map[string]bool{"client_id": true}))
	assert.Equal(t, "another", repo.store[id].AuthConfig.ClientID)
	assert.Empty(t, repo.store[id].AuthConfig.ClientSecret, "main PUT never writes the secret")
}

func TestUpdateMCPCredentials_WritesClientSecret(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "stored-api", "stored-token")
	secret := "client-secret"

	got, err := svc.UpdateMCPCredentials(ctx, 1, id, nil, nil, &secret)
	require.NoError(t, err)
	assert.Equal(t, "client-secret", got.AuthConfig.ClientSecret)
	assert.Equal(t, "stored-api", repo.store[id].AuthConfig.APIKey, "other fields untouched")

	require.NoError(t, svc.ClearMCPCredential(ctx, 1, id, "client_secret"))
	assert.Empty(t, repo.store[id].AuthConfig.ClientSecret)
	assert.Equal(t, "stored-token", repo.store[id].AuthConfig.Token)
}

// Connections are built with the pre-registered client, so changing it
// rebuilds them, while a PUT that sends the same value (the dialog sends
// client_id on every OAuth save) keeps them.
func TestUpdateMCPService_ClientIDChangeRebuildsConnections(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	upstream := sdkserver.NewStreamableHTTPServer(sdkserver.NewMCPServer("test", "1"), sdkserver.WithStateLess(true))
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)

	ctx := context.Background()
	svc, repo := newTestService()
	t.Cleanup(svc.mcpManager.Shutdown)
	url := server.URL
	repo.store["svc"] = &types.MCPService{
		ID: "svc", TenantID: 1, Name: "test", Enabled: true, URL: &url,
		TransportType: types.MCPTransportHTTPStreamable,
		AuthConfig:    &types.MCPAuthConfig{ClientID: "pre-registered"},
	}
	connect := func() {
		t.Helper()
		_, err := svc.mcpManager.GetOrCreateClient(ctx, repo.store["svc"])
		require.NoError(t, err)
		_, ok := svc.mcpManager.GetClient("svc")
		require.True(t, ok)
	}
	update := func(clientID string) {
		t.Helper()
		require.NoError(t, svc.UpdateMCPService(ctx, &types.MCPService{
			ID: "svc", TenantID: 1, AuthConfig: &types.MCPAuthConfig{ClientID: clientID},
		}, map[string]bool{"client_id": true}))
	}

	connect()
	update("pre-registered")
	_, ok := svc.mcpManager.GetClient("svc")
	assert.True(t, ok, "the same client_id keeps the connection")

	update("another")
	_, ok = svc.mcpManager.GetClient("svc")
	assert.False(t, ok, "a new client_id rebuilds the connection")
}

func TestWorkspaceMCPCreateRejectsReservedIdentity(t *testing.T) {
	svc, repo := newTestService()
	for _, entry := range []*types.MCPService{
		{TenantID: 7, IsBuiltin: true}, {TenantID: 7, ID: "chosen"}, {TenantID: 0},
	} {
		require.Error(t, svc.CreateMCPService(context.Background(), entry))
	}
	require.Empty(t, repo.store)
}

func TestUpdateMCPServiceBindsOAuthMetadata(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "", "")
	config := &types.MCPAuthConfig{
		AuthType: types.MCPAuthOAuth, ClientSecret: "stored", AuthServerMetadataURL: "https://127.0.0.1/metadata",
	}
	repo.store[id].AuthConfig = config
	upd := &types.MCPService{
		ID: id, TenantID: 1, AuthConfig: &types.MCPAuthConfig{AuthServerMetadataURL: "https://127.0.0.1/other"},
	}
	require.ErrorIs(t, svc.UpdateMCPService(ctx, upd, nil), types.ErrMCPOAuthEndpointMove)
	require.Equal(t, "https://127.0.0.1/metadata", repo.store[id].AuthConfig.AuthServerMetadataURL)
	upd.AuthConfig.AuthServerMetadataURL = ""
	require.NoError(t, svc.UpdateMCPService(ctx, upd, nil))
	require.Equal(t, "https://127.0.0.1/metadata", repo.store[id].AuthConfig.AuthServerMetadataURL)
	require.Equal(t, "stored", repo.store[id].AuthConfig.ClientSecret)
}

// ---- Update / Delete: builtin refusal and not-found sentinels ----

func TestUpdateMCPService_RejectsBuiltin(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "", "")
	repo.store[id].IsBuiltin = true
	original := repo.store[id].Name

	err := svc.UpdateMCPService(ctx, &types.MCPService{
		ID: id, TenantID: 1, Name: "should-not-stick",
	}, map[string]bool{})
	require.ErrorIs(t, err, types.ErrMCPServiceBuiltin)
	assert.Equal(t, original, repo.store[id].Name)
	assert.True(t, repo.store[id].IsBuiltin)
}

func TestDeleteMCPService_RejectsBuiltin(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	id := seedService(t, repo, "", "")
	repo.store[id].IsBuiltin = true

	err := svc.DeleteMCPService(ctx, 1, id)
	require.ErrorIs(t, err, types.ErrMCPServiceBuiltin)
	_, ok := repo.store[id]
	assert.True(t, ok, "builtin row must stay in the store")
}

func TestUpdateMCPService_NotFound(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTestService()

	err := svc.UpdateMCPService(ctx, &types.MCPService{
		ID: "missing", TenantID: 1, Name: "x",
	}, map[string]bool{})
	require.ErrorIs(t, err, types.ErrMCPServiceNotFound)
}

func TestDeleteMCPService_NotFound(t *testing.T) {
	ctx := context.Background()
	svc, _ := newTestService()

	err := svc.DeleteMCPService(ctx, 1, "missing")
	require.ErrorIs(t, err, types.ErrMCPServiceNotFound)
}
