package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/mcp"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	sdkserver "github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/require"
)

const mcpOAuthTestTenant = uint64(7)

type mcpOAuthTestRepo struct {
	interfaces.MCPOAuthRepository
	mu      sync.Mutex
	clients map[string]*types.MCPOAuthClient
	tokens  map[string]*types.MCPOAuthToken
}

func mcpOAuthTestTokenKey(tenantID uint64, principal types.Principal, serviceID string) string {
	return fmt.Sprintf("%d|%s|%s", tenantID, principal.StorageID(), serviceID)
}

func (r *mcpOAuthTestRepo) GetClient(
	_ context.Context, tenantID uint64, serviceID string,
) (*types.MCPOAuthClient, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.clients[fmt.Sprintf("%d|%s", tenantID, serviceID)], nil
}

func (r *mcpOAuthTestRepo) SaveClient(_ context.Context, client *types.MCPOAuthClient) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clients[fmt.Sprintf("%d|%s", client.TenantID, client.ServiceID)] = client
	return nil
}

func (r *mcpOAuthTestRepo) SaveClientIfAbsent(
	_ context.Context, client *types.MCPOAuthClient,
) (*types.MCPOAuthClient, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := fmt.Sprintf("%d|%s", client.TenantID, client.ServiceID)
	if existing := r.clients[key]; existing != nil {
		return existing, false, nil
	}
	r.clients[key] = client
	return client, true, nil
}

func (r *mcpOAuthTestRepo) GetTokenForPrincipal(
	_ context.Context, tenantID uint64, principal types.Principal, serviceID string,
) (*types.MCPOAuthToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tokens[mcpOAuthTestTokenKey(tenantID, principal, serviceID)], nil
}

func (r *mcpOAuthTestRepo) SaveTokenForPrincipal(_ context.Context, token *types.MCPOAuthToken) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	principal := types.Principal{Type: token.PrincipalType, ID: token.PrincipalID}
	r.tokens[mcpOAuthTestTokenKey(token.TenantID, principal, token.ServiceID)] = token
	return nil
}

func (r *mcpOAuthTestRepo) DeleteTokenForPrincipal(
	_ context.Context, tenantID uint64, principal types.Principal, serviceID string,
) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tokens, mcpOAuthTestTokenKey(tenantID, principal, serviceID))
	return nil
}

type mcpOAuthTestServiceRepo struct {
	interfaces.MCPServiceRepository
	service *types.MCPService
}

func (r mcpOAuthTestServiceRepo) GetByID(_ context.Context, _ uint64, id string) (*types.MCPService, error) {
	if r.service.ID == id {
		return r.service, nil
	}
	return nil, nil
}

// mcpOAuthTestEnv is an OAuth MCP service whose authorization server and MCP
// server run in process, with a handler wired to a real connection manager.
type mcpOAuthTestEnv struct {
	service *types.MCPService
	repo    *mcpOAuthTestRepo
	oauth   *mcp.OAuthManager
	manager *mcp.MCPManager
	handler *MCPOAuthHandler

	mu         sync.Mutex
	tokenForms []url.Values
	// tokenReply, when set, answers token requests instead of a fixed token.
	tokenReply func(w http.ResponseWriter)
}

func newMCPOAuthTestEnv(t *testing.T) *mcpOAuthTestEnv {
	t.Setenv("APP_EXTERNAL_URL", "https://app.example.com")
	t.Helper()
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	secutils.ResetSSRFWhitelistForTest()
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)

	mux := http.NewServeMux()
	var serverURL string
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                 serverURL,
			"authorization_endpoint": serverURL + "/authorize",
			"token_endpoint":         serverURL + "/token",
		})
	})
	env := &mcpOAuthTestEnv{}
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = r.ParseForm()
		env.mu.Lock()
		env.tokenForms = append(env.tokenForms, r.PostForm)
		reply := env.tokenReply
		env.mu.Unlock()
		if reply != nil {
			reply(w)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "access-new",
			"token_type":   "Bearer",
			"expires_in":   3600,
		})
	})
	mux.Handle("/mcp", sdkserver.NewStreamableHTTPServer(
		sdkserver.NewMCPServer("test", "1"), sdkserver.WithStateLess(true),
	))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	serverURL = server.URL

	serviceURL := server.URL + "/mcp"
	service := &types.MCPService{
		ID:            "svc-1",
		TenantID:      mcpOAuthTestTenant,
		Enabled:       true,
		TransportType: types.MCPTransportHTTPStreamable,
		URL:           &serviceURL,
		AuthConfig: &types.MCPAuthConfig{
			AuthType:              types.MCPAuthOAuth,
			AuthServerMetadataURL: server.URL + "/.well-known/oauth-authorization-server",
		},
	}
	repo := &mcpOAuthTestRepo{
		clients: map[string]*types.MCPOAuthClient{},
		tokens:  map[string]*types.MCPOAuthToken{},
	}
	oauth := mcp.NewOAuthManager(repo, mcpOAuthTestServiceRepo{service: service}, nil)
	manager := mcp.NewMCPManager(repo)
	t.Cleanup(manager.Shutdown)
	env.service = service
	env.repo = repo
	env.oauth = oauth
	env.manager = manager
	env.handler = NewMCPOAuthHandler(oauth, manager, mcpOAuthTestServices{service: service}, nil, nil)
	return env
}

// mcpOAuthTestServices serves the environment's single MCP service.
type mcpOAuthTestServices struct {
	interfaces.MCPServiceService
	service *types.MCPService
}

func (s mcpOAuthTestServices) GetMCPServiceByID(_ context.Context, _ uint64, id string) (*types.MCPService, error) {
	if s.service.ID == id {
		return s.service, nil
	}
	return nil, nil
}

func (e *mcpOAuthTestEnv) registerClient(t *testing.T, clientID string) {
	t.Helper()
	require.NoError(t, e.repo.SaveClient(context.Background(), &types.MCPOAuthClient{
		TenantID: mcpOAuthTestTenant, ServiceID: e.service.ID, ClientID: clientID,
		RedirectURI: "https://app.example.com/api/v1/mcp-oauth/callback",
	}))
}

// connect authorizes principal and opens its cached connection.
func (e *mcpOAuthTestEnv) connect(t *testing.T, principal types.Principal) mcp.MCPClient {
	t.Helper()
	require.NoError(t, e.repo.SaveTokenForPrincipal(context.Background(), &types.MCPOAuthToken{
		TenantID:      mcpOAuthTestTenant,
		PrincipalType: principal.Type,
		PrincipalID:   principal.ID,
		ServiceID:     e.service.ID,
		AccessToken:   "access-" + principal.ID,
		TokenType:     "Bearer",
		ExpiresAt:     time.Now().Add(time.Hour),
	}))
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, mcpOAuthTestTenant)
	ctx, cancel := context.WithTimeout(types.WithPrincipal(ctx, principal), 5*time.Second)
	defer cancel()
	client, err := e.manager.GetOrCreateClient(ctx, e.service)
	require.NoError(t, err)
	return client
}

func (e *mcpOAuthTestEnv) start(t *testing.T, principal types.Principal) (string, *http.Cookie) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(
		http.MethodPost, "/oauth/authorize-url",
		strings.NewReader(`{"redirect_uri":"https://app.example.com/api/v1/mcp-oauth/callback",`+
			`"frontend_redirect":"/settings"}`),
	)
	c.Request = req.WithContext(types.WithPrincipal(req.Context(), principal))
	c.Params = gin.Params{{Key: "id", Value: e.service.ID}}
	c.Set(types.TenantIDContextKey.String(), mcpOAuthTestTenant)
	e.handler.AuthorizeURL(c)
	require.Empty(t, c.Errors)
	var resp struct{ Data mcp.BrowserLogin }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.NotEmpty(t, resp.Data.Attempt)
	cookies := w.Result().Cookies()
	require.Len(t, cookies, 1)
	cookie := cookies[0]
	require.True(t, cookie.HttpOnly && cookie.Secure)
	require.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
	require.NotContains(t, w.Body.String(), cookie.Value)
	return resp.Data.Attempt, cookie
}

func (e *mcpOAuthTestEnv) callback(t *testing.T, state string, cookie *http.Cookie, issuers ...string) string {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	query := url.Values{"state": {state}, "code": {"code"}, "iss": issuers}
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/mcp-oauth/callback?"+query.Encode(), nil)
	if cookie != nil {
		c.Request.AddCookie(cookie)
	}
	e.handler.Callback(c)
	require.Equal(t, http.StatusFound, w.Code)
	return w.Header().Get("Location")
}

func (e *mcpOAuthTestEnv) authorize(t *testing.T, principal types.Principal) {
	t.Helper()
	state, cookie := e.start(t, principal)
	require.Equal(t, "/settings#mcp_oauth_result=success", e.callback(t, state, cookie))
}

func TestMCPOAuthBindsEachAttemptToBrowserAndIssuer(t *testing.T) {
	e := newMCPOAuthTestEnv(t)
	e.registerClient(t, "client-1")
	principal := types.Principal{Type: types.PrincipalWebUser, ID: "alice"}
	state, cookie := e.start(t, principal)
	_, other := e.start(t, principal)
	require.NotEqual(t, other.Name, cookie.Name)
	require.Contains(t, e.callback(t, state, nil), "mcp_oauth_error")
	require.Contains(t, e.callback(t, state, other), "mcp_oauth_error")
	require.Contains(t, e.callback(t, state, cookie, ""), "mcp_oauth_error")
	require.Contains(t, e.callback(t, state, cookie, "issuer", "issuer"), "mcp_oauth_error")
	require.Contains(t, e.callback(t, state, cookie, "https://different.example.com"), "mcp_oauth_error")
	state, cookie = e.start(t, principal)
	cookie.Value = other.Value
	require.Contains(t, e.callback(t, state, cookie), "mcp_oauth_error")
	require.Empty(t, e.tokenForms)
	state, cookie = e.start(t, principal)
	require.Contains(t, e.callback(t, state, cookie), "mcp_oauth_result=success")
	require.Contains(t, e.callback(t, state, cookie), "mcp_oauth_error")
	require.Len(t, e.tokenForms, 1)
}

func TestMCPOAuthIMPairing(t *testing.T) {
	e := newMCPOAuthTestEnv(t)
	e.registerClient(t, "client-1")
	login, err := e.oauth.StartAuthorizationForService(
		context.Background(), mcpOAuthTestTenant,
		types.Principal{Type: types.PrincipalIMUser, ID: "im-user"},
		e.service.ID, "https://app.example.com/api/v1/mcp-oauth/callback", "/settings",
	)
	require.NoError(t, err)
	require.NotContains(t, login.URL, login.PairingCode)
	pair := func(origin string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, login.URL, strings.NewReader("code="+login.PairingCode))
		c.Request.Header.Set("Origin", origin)
		c.Request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		e.handler.Pair(c)
		c.Writer.WriteHeaderNow()
		return w
	}
	require.Equal(t, 403, pair("https://other.example.com").Code)
	w := pair("https://app.example.com")
	require.Equal(t, 303, w.Code)
	require.Equal(t, 400, pair("https://app.example.com").Code)
	require.Len(t, w.Result().Cookies(), 1)
	require.Contains(t, e.callback(t, login.Attempt, w.Result().Cookies()[0]), "mcp_oauth_result=success")
}

func TestMCPOAuthCallbackRecyclesOnlyTheAuthorizingUsersConnection(t *testing.T) {
	env := newMCPOAuthTestEnv(t)
	env.registerClient(t, "client-1")
	alice := types.Principal{Type: types.PrincipalWebUser, ID: "alice"}
	bob := types.Principal{Type: types.PrincipalWebUser, ID: "bob"}
	aliceConn, bobConn := env.connect(t, alice), env.connect(t, bob)

	env.authorize(t, alice)

	require.False(t, aliceConn.IsConnected())
	require.True(t, bobConn.IsConnected(), "another user's connection and its in-flight calls are left alone")
}

func TestMCPOAuthAuthorizeRejectsAnExternalFrontendRedirectWith400(t *testing.T) {
	env := newMCPOAuthTestEnv(t)
	t.Setenv("APP_EXTERNAL_URL", "https://app.example")
	alice := types.Principal{Type: types.PrincipalWebUser, ID: "alice"}
	router := gin.New()
	router.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), mcpOAuthTestTenant)
		c.Request = c.Request.WithContext(types.WithPrincipal(c.Request.Context(), alice))
		c.Next()
	})
	router.POST("/mcp-services/:id/oauth/authorize-url", env.handler.AuthorizeURL)
	w := mcpMutationRequest(t, router, http.MethodPost, "/mcp-services/svc-1/oauth/authorize-url",
		`{"redirect_uri":"https://app.example/api/v1/mcp-oauth/callback",`+
			`"frontend_redirect":"https://other.example/settings"}`)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	require.Contains(t, decodeMCPError(t, w).Error.Message, "frontend_redirect")
	require.NotContains(t, w.Body.String(), "authorization_attempt")
	require.NotContains(t, w.Body.String(), "authorization_url")
}

// The client registration is shared by every user of the service. Once it has
// been replaced, for example by another replica re-registering after the old
// client was rejected, connections still holding the old client ID are
// recycled by the next authorization as well.
func TestMCPOAuthCallbackRecyclesConnectionsOfAReplacedRegistration(t *testing.T) {
	env := newMCPOAuthTestEnv(t)
	env.registerClient(t, "client-1")
	alice := types.Principal{Type: types.PrincipalWebUser, ID: "alice"}
	bob := types.Principal{Type: types.PrincipalWebUser, ID: "bob"}
	aliceConn, bobConn := env.connect(t, alice), env.connect(t, bob)
	env.registerClient(t, "client-2")
	carol := types.Principal{Type: types.PrincipalWebUser, ID: "carol"}
	carolConn := env.connect(t, carol)

	env.authorize(t, alice)

	require.False(t, aliceConn.IsConnected())
	require.False(t, bobConn.IsConnected(), "built with the replaced client registration")
	require.True(t, carolConn.IsConnected(), "built with the current client registration")
}

func TestMCPOAuthRevokeRecyclesOnlyTheRevokingUsersConnection(t *testing.T) {
	env := newMCPOAuthTestEnv(t)
	env.registerClient(t, "client-1")
	alice := types.Principal{Type: types.PrincipalWebUser, ID: "alice"}
	bob := types.Principal{Type: types.PrincipalWebUser, ID: "bob"}
	aliceConn, bobConn := env.connect(t, alice), env.connect(t, bob)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodDelete, "/mcp-services/svc-1/oauth/token", nil)
	c.Request = req.WithContext(types.WithPrincipal(req.Context(), alice))
	c.Params = gin.Params{{Key: "id", Value: env.service.ID}}
	c.Set(types.TenantIDContextKey.String(), mcpOAuthTestTenant)
	env.handler.Revoke(c)
	c.Writer.WriteHeaderNow()

	require.Equal(t, http.StatusNoContent, w.Code)
	token, err := env.repo.GetTokenForPrincipal(context.Background(), mcpOAuthTestTenant, alice, env.service.ID)
	require.NoError(t, err)
	require.Nil(t, token)
	require.False(t, aliceConn.IsConnected())
	require.True(t, bobConn.IsConnected())
}

// postAssertion calls AssertionGrant as principal with the given JSON body.
func (e *mcpOAuthTestEnv) postAssertion(
	t *testing.T, principal types.Principal, serviceID, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, engine := gin.CreateTestContext(w)
	engine.Use(middleware.ErrorHandler())
	engine.POST("/mcp-services/:id/oauth/assertion", func(c *gin.Context) {
		c.Request = c.Request.WithContext(types.WithPrincipal(c.Request.Context(), principal))
		c.Set(types.TenantIDContextKey.String(), mcpOAuthTestTenant)
		e.handler.AssertionGrant(c)
	})
	c.Request = httptest.NewRequest(
		http.MethodPost, "/mcp-services/"+serviceID+"/oauth/assertion", strings.NewReader(body),
	)
	c.Request.Header.Set("Content-Type", "application/json")
	engine.HandleContext(c)
	return w
}

func TestMCPOAuthAssertionGrantStoresTheTokenAndRecyclesTheUsersConnection(t *testing.T) {
	env := newMCPOAuthTestEnv(t)
	env.registerClient(t, "client-1")
	alice := types.Principal{Type: types.PrincipalAPIExternalUser, ID: "7:alice"}
	bob := types.Principal{Type: types.PrincipalAPIExternalUser, ID: "7:bob"}
	aliceConn, bobConn := env.connect(t, alice), env.connect(t, bob)

	w := env.postAssertion(t, alice, env.service.ID, `{"assertion":"signed.jwt.value"}`)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Data mcp.OAuthAuthorizationStatus `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.True(t, body.Data.Authorized)
	require.NotNil(t, body.Data.ExpiresAt)
	require.Len(t, env.tokenForms, 1)
	require.Equal(t, "urn:ietf:params:oauth:grant-type:jwt-bearer", env.tokenForms[0].Get("grant_type"))
	require.Equal(t, "signed.jwt.value", env.tokenForms[0].Get("assertion"))
	require.Equal(t, "client-1", env.tokenForms[0].Get("client_id"))
	token, err := env.repo.GetTokenForPrincipal(context.Background(), mcpOAuthTestTenant, alice, env.service.ID)
	require.NoError(t, err)
	require.Equal(t, "access-new", token.AccessToken)
	require.False(t, aliceConn.IsConnected())
	require.True(t, bobConn.IsConnected(), "another user's connection and its in-flight calls are left alone")
}

func TestMCPOAuthAssertionGrantReportsARejectedAssertion(t *testing.T) {
	env := newMCPOAuthTestEnv(t)
	env.registerClient(t, "client-1")
	env.tokenReply = func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant"})
	}
	alice := types.Principal{Type: types.PrincipalAPIExternalUser, ID: "7:alice"}

	w := env.postAssertion(t, alice, env.service.ID, `{"assertion":"signed.jwt.value"}`)

	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "invalid_grant")
	require.NotContains(t, w.Body.String(), "signed.jwt.value")
	token, err := env.repo.GetTokenForPrincipal(context.Background(), mcpOAuthTestTenant, alice, env.service.ID)
	require.NoError(t, err)
	require.Nil(t, token)
}

func TestMCPOAuthAssertionGrantReportsATemporaryFailure(t *testing.T) {
	env := newMCPOAuthTestEnv(t)
	env.registerClient(t, "client-1")
	env.tokenReply = func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "temporarily_unavailable"})
	}
	alice := types.Principal{Type: types.PrincipalAPIExternalUser, ID: "7:alice"}

	w := env.postAssertion(t, alice, env.service.ID, `{"assertion":"signed.jwt.value"}`)

	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
}

func TestMCPOAuthAssertionGrantValidatesTheRequest(t *testing.T) {
	alice := types.Principal{Type: types.PrincipalAPIExternalUser, ID: "7:alice"}
	cases := []struct {
		name      string
		principal types.Principal
		serviceID string
		body      string
		oauth     bool
		client    bool
		status    int
	}{
		{"no principal", types.Principal{}, "svc-1", `{"assertion":"a.b.c"}`, true, true, http.StatusUnauthorized},
		{"empty assertion", alice, "svc-1", `{"assertion":"  "}`, true, true, http.StatusBadRequest},
		{"malformed body", alice, "svc-1", `{"assertion":`, true, true, http.StatusBadRequest},
		{
			"body over the limit", alice, "svc-1",
			`{"assertion":"` + strings.Repeat("a", mcpOAuthAssertionMaxBytes) + `"}`, true, true, http.StatusBadRequest,
		},
		{"unknown service", alice, "svc-x", `{"assertion":"a.b.c"}`, true, true, http.StatusNotFound},
		{"service without OAuth", alice, "svc-1", `{"assertion":"a.b.c"}`, false, true, http.StatusBadRequest},
		{"no registered client", alice, "svc-1", `{"assertion":"a.b.c"}`, true, false, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newMCPOAuthTestEnv(t)
			if tc.client {
				env.registerClient(t, "client-1")
			}
			if !tc.oauth {
				env.service.AuthConfig.AuthType = types.MCPAuthAPIKey
			}

			w := env.postAssertion(t, tc.principal, tc.serviceID, tc.body)

			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Empty(t, env.tokenForms, "an invalid request never reaches the authorization server")
		})
	}
}

// With a pre-registered client the authorization server needs no
// registration endpoint (this one has none), and an authorization recycles
// only the authorizing user's connection: a pre-registered client is never a
// replaced registration, even though no registration is stored.
func TestMCPOAuthCallbackWithAPreRegisteredClientRecyclesOnlyTheAuthorizingUsersConnection(t *testing.T) {
	env := newMCPOAuthTestEnv(t)
	env.service.AuthConfig.ClientID = "pre-registered"
	alice := types.Principal{Type: types.PrincipalWebUser, ID: "alice"}
	bob := types.Principal{Type: types.PrincipalWebUser, ID: "bob"}
	aliceConn, bobConn := env.connect(t, alice), env.connect(t, bob)

	env.authorize(t, alice)

	require.Equal(t, "pre-registered", env.tokenForms[len(env.tokenForms)-1].Get("client_id"))
	require.False(t, aliceConn.IsConnected())
	require.True(t, bobConn.IsConnected())
}
