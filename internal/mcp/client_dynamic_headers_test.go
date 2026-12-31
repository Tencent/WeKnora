package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	sdk "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/require"
)

// headerRecorder notes the X-Scope-Token header of every JSON-RPC POST by method.
type headerRecorder struct {
	mu               sync.Mutex
	seen             map[string][]string
	unauthorizedOnce bool
	requestRetryOnce bool
	redirectStatus   int
}

func (r *headerRecorder) wrap(t *testing.T, legacy bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/login" {
			t.Error("an MCP request carrying a session secret followed a redirect")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.Method == http.MethodPost {
			body, err := io.ReadAll(req.Body)
			if err != nil {
				t.Error(err)
				return
			}
			req.Body = io.NopCloser(bytes.NewReader(body))
			var msg struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(body, &msg)
			r.mu.Lock()
			if r.seen == nil {
				r.seen = map[string][]string{}
			}
			r.seen[msg.Method] = append(r.seen[msg.Method], req.Header.Get("X-Scope-Token"))
			reject := r.unauthorizedOnce && msg.Method == "tools/call" && len(r.seen[msg.Method]) == 1
			retry := r.requestRetryOnce && msg.Method == "tools/call" && len(r.seen[msg.Method]) == 1
			r.mu.Unlock()
			if r.redirectStatus != 0 && msg.Method == "tools/call" {
				http.Redirect(w, req, "/login", r.redirectStatus)
				return
			}
			if reject {
				http.Error(w, "authorization required", http.StatusUnauthorized)
				return
			}
			if retry {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0", "id": msg.ID,
					"result": map[string]any{
						"content": []any{}, "resultType": "input_required",
						"inputRequests": map[string]any{}, "requestState": "retry",
					},
				})
				return
			}
			if legacy && msg.Method == "server/discover" {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0", "id": msg.ID,
					"error": map[string]any{"code": -32601, "message": "Method not found"},
				})
				return
			}
		}
		next.ServeHTTP(w, req)
	})
}

func (r *headerRecorder) values(method string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.seen[method]...)
}

func newDynamicHeaderPeer(t *testing.T, transport string) (*types.MCPService, *headerRecorder) {
	t.Helper()
	peer := server.NewMCPServer("dynamic-headers", "1")
	peer.AddTool(sdk.NewTool("echo"), func(context.Context, sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return sdk.NewToolResultText("ok"), nil
	})
	rec := &headerRecorder{}
	svc := &types.MCPService{ID: "dyn-" + transport, Name: "dyn", Enabled: true}
	switch transport {
	case "sse":
		httpServer := httptest.NewServer(rec.wrap(t, false, server.NewSSEServer(peer)))
		t.Cleanup(httpServer.Close)
		url := httpServer.URL + "/sse"
		svc.URL, svc.TransportType = &url, types.MCPTransportSSE
	default:
		handler := server.NewStreamableHTTPServer(peer, server.WithStateLess(true))
		httpServer := httptest.NewServer(rec.wrap(t, transport == "legacy", handler))
		t.Cleanup(httpServer.Close)
		svc.URL, svc.TransportType = &httpServer.URL, types.MCPTransportHTTPStreamable
	}
	return svc, rec
}

// secretHeaders resolves h as headers that all carry session secrets.
func secretHeaders(h http.Header) ToolHeaders { return ToolHeaders{Header: h, Secrets: h} }

// Session secrets ride on tools/call only. tools/list, including the listing a
// modern call makes before executing, never carries them, so a server's tool
// directory cannot vary by session.
func TestCallToolSendsHeadersOnTheCallOnly(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	for _, transport := range []string{"modern", "legacy", "sse"} {
		t.Run(transport, func(t *testing.T) {
			svc, rec := newDynamicHeaderPeer(t, transport)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			manager := NewMCPManager(nil)
			t.Cleanup(manager.Shutdown)
			c, err := manager.GetOrCreateClient(ctx, svc)
			require.NoError(t, err)

			first := http.Header{"X-Scope-Token": {"session-a"}}
			resolve := func(context.Context) (ToolHeaders, error) { return secretHeaders(first), nil }
			_, err = c.CallTool(ctx, "echo", map[string]interface{}{}, resolve)
			require.NoError(t, err)
			_, err = c.ListTools(ctx)
			require.NoError(t, err)
			_, err = c.CallTool(ctx, "echo", map[string]interface{}{}, func(context.Context) (ToolHeaders, error) {
				return secretHeaders(http.Header{"X-Scope-Token": {"session-b"}}), nil
			})
			require.NoError(t, err)
			_, err = c.CallTool(ctx, "echo", map[string]interface{}{}, nil)
			require.NoError(t, err)

			require.Equal(t, []string{"session-a", "session-b", ""}, rec.values("tools/call"))
			lists := rec.values("tools/list")
			require.NotEmpty(t, lists)
			for _, v := range lists {
				require.Empty(t, v, "tools/list must not carry session secrets")
			}
			require.Equal(t, http.Header{"X-Scope-Token": {"session-a"}}, first,
				"the caller's headers are not modified")
			require.Equal(t, 1, manager.GetActiveClients(), "sessions share the service connection")
		})
	}
}

func TestCallToolDoesNotRedirectSessionSecrets(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	sent := http.Header{"X-Scope-Token": {"private"}}
	// Built-in values are not checked in results, but are still never redirected.
	for name, headers := range map[string]ToolHeaders{"secret": secretHeaders(sent), "builtin": {Header: sent}} {
		for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
			svc, rec := newDynamicHeaderPeer(t, "modern")
			rec.redirectStatus = status
			manager := NewMCPManager(nil)
			t.Cleanup(manager.Shutdown)
			c, err := manager.GetOrCreateClient(t.Context(), svc)
			require.NoError(t, err)
			_, err = c.CallTool(t.Context(), "echo", nil, func(context.Context) (ToolHeaders, error) {
				return headers, nil
			})
			require.ErrorIs(t, err, ErrToolCallOutcomeUnknown, name)
			require.Equal(t, []string{"private"}, rec.values("tools/call"), name)
		}
	}
}

func TestSessionSecretRejectsDowngradedSSEEndpoint(t *testing.T) {
	origin, err := url.Parse("https://mcp.example/sse")
	require.NoError(t, err)
	transport := &toolHeaderTransport{origin: origin}
	headers := http.Header{"X-Scope-Token": {"private"}}
	ctx := context.WithValue(t.Context(), toolHeadersKey{}, &toolHeaders{sent: headers})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://mcp.example/messages", nil)
	require.NoError(t, err)
	req.Header = headers
	_, err = transport.RoundTrip(req)
	require.ErrorContains(t, err, "different destination")
}

func TestCallToolResolvesHeadersOnSDKRetry(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	for _, required := range []bool{false, true} {
		svc, rec := newDynamicHeaderPeer(t, "modern")
		rec.requestRetryOnce = true
		manager := NewMCPManager(nil)
		t.Cleanup(manager.Shutdown)
		c, err := manager.GetOrCreateClient(t.Context(), svc)
		require.NoError(t, err)
		_, err = c.CallTool(t.Context(), "echo", nil, func(context.Context) (ToolHeaders, error) {
			if len(rec.values("tools/call")) == 0 {
				return secretHeaders(http.Header{"X-Scope-Token": {"before-retry"}}), nil
			}
			if required {
				return ToolHeaders{}, &MissingSessionSecretError{Service: svc.Name, Names: []string{"scope"}}
			}
			return ToolHeaders{}, nil
		})
		if required {
			var missing *MissingSessionSecretError
			require.ErrorAs(t, err, &missing)
			require.NotErrorIs(t, err, ErrToolCallOutcomeUnknown)
			require.Equal(t, []string{"before-retry"}, rec.values("tools/call"))
		} else {
			require.NoError(t, err)
			require.Equal(t, []string{"before-retry", ""}, rec.values("tools/call"))
		}
	}
}

func TestCallToolResolvesHeadersAfterOAuthRefresh(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	for _, required := range []bool{false, true} {
		svc, seen := newDynamicHeaderPeer(t, "modern")
		seen.unauthorizedOnce = true
		runtime, repo, refreshes, closeIssuer := newOAuthLifecycleFixture(t, http.StatusOK, map[string]any{
			"access_token": "renewed", "token_type": "Bearer", "expires_in": 3600,
		})
		t.Cleanup(closeIssuer)
		repo.tokens[fakeOAuthKey(7, runtime.principal, "svc-1")].ExpiresAt = time.Now().Add(time.Hour)
		c, err := NewMCPClient(&ClientConfig{Service: svc})
		require.NoError(t, err)
		t.Cleanup(func() { _ = c.Disconnect() })
		require.NoError(t, c.Connect(t.Context()))
		_, err = c.Initialize(t.Context())
		require.NoError(t, err)
		c.(*mcpGoClient).oauth = runtime
		_, err = c.CallTool(t.Context(), "echo", nil, func(context.Context) (ToolHeaders, error) {
			if refreshes.Load() == 0 {
				return secretHeaders(http.Header{"X-Scope-Token": {"before-refresh"}}), nil
			}
			if required {
				return ToolHeaders{}, &MissingSessionSecretError{Service: svc.Name, Names: []string{"scope"}}
			}
			return ToolHeaders{}, nil
		})
		require.EqualValues(t, 1, refreshes.Load())
		if required {
			var missing *MissingSessionSecretError
			require.ErrorAs(t, err, &missing)
			require.NotErrorIs(t, err, ErrToolCallOutcomeUnknown)
			require.Equal(t, []string{"before-refresh"}, seen.values("tools/call"))
		} else {
			require.NoError(t, err)
			require.Equal(t, []string{"before-refresh", ""}, seen.values("tools/call"))
		}
	}
}

type fakeSecretSource struct {
	values map[string]map[string]string
	err    error
	calls  []string
}

func (f *fakeSecretSource) SessionSecrets(
	_ context.Context, tenantID uint64, sessionID string, names []string,
) (map[string]string, error) {
	f.calls = append(f.calls, sessionID)
	if tenantID != 7 {
		return map[string]string{}, nil
	}
	if f.err != nil {
		return nil, f.err
	}
	out := map[string]string{}
	for _, name := range names {
		if v, ok := f.values[sessionID][name]; ok {
			out[name] = v
		}
	}
	return out, nil
}

func TestDynamicHeadersResolvesMappedSecrets(t *testing.T) {
	ctx := context.Background()
	manager := NewMCPManager(nil)
	t.Cleanup(manager.Shutdown)
	src := &fakeSecretSource{values: map[string]map[string]string{"s1": {"scope_token": "tok", "tenant": "acme"}}}
	manager.SetSessionSecretSource(src)
	mappings := []types.MCPDynamicHeader{
		{
			Header: "X-Scope-Token", Source: types.MCPDynamicHeaderSourceSessionSecret,
			Name: "scope_token", Required: true,
		},
		{Header: "X-Tenant", Source: types.MCPDynamicHeaderSourceSessionSecret, Name: "tenant"},
		{Header: "X-Optional", Source: types.MCPDynamicHeaderSourceSessionSecret, Name: "optional"},
	}
	svc := &types.MCPService{Name: "scoped", TenantID: 7, AuthConfig: &types.MCPAuthConfig{DynamicHeaders: mappings}}

	headers, err := manager.DynamicHeaders(ctx, svc, "s1")
	require.NoError(t, err)
	require.Equal(t, http.Header{"X-Scope-Token": {"tok"}, "X-Tenant": {"acme"}}, headers)

	_, err = manager.DynamicHeaders(ctx, svc, "s2")
	var missing *MissingSessionSecretError
	require.ErrorAs(t, err, &missing)
	require.Equal(t, []string{"scope_token"}, missing.Names)

	plain := &types.MCPService{Name: "plain", AuthConfig: &types.MCPAuthConfig{}}
	unmapped, err := manager.DynamicHeaders(ctx, plain, "s1")
	require.NoError(t, err)
	require.Nil(t, unmapped)
	require.Equal(t, []string{"s1", "s2"}, src.calls, "an unmapped service reads no secrets")

	// A shared agent's service belongs to another workspace: the session's
	// secrets are not read for it, so a required one is missing.
	shared := *svc
	shared.TenantID = 9
	_, err = manager.DynamicHeaders(ctx, &shared, "s1")
	require.ErrorAs(t, err, &missing)

	src.err = context.DeadlineExceeded
	_, err = manager.DynamicHeaders(ctx, svc, "s1")
	require.Error(t, err)
	require.NotContains(t, err.Error(), "tok")
}

func builtinMappings() []types.MCPDynamicHeader {
	return []types.MCPDynamicHeader{
		{Header: "X-Caller-Type", Source: types.MCPDynamicHeaderSourceBuiltin, Name: types.MCPBuiltinPrincipalType},
		{Header: "X-Caller-Id", Source: types.MCPDynamicHeaderSourceBuiltin, Name: types.MCPBuiltinPrincipalID},
		{Header: "X-Acting-Via", Source: types.MCPDynamicHeaderSourceBuiltin, Name: types.MCPBuiltinActingVia},
	}
}

func TestDynamicHeadersResolvesBuiltinValuesFromTheCaller(t *testing.T) {
	manager := NewMCPManager(nil)
	t.Cleanup(manager.Shutdown)
	src := &fakeSecretSource{}
	manager.SetSessionSecretSource(src)
	svc := &types.MCPService{
		Name: "caller-aware", TenantID: 7,
		AuthConfig: &types.MCPAuthConfig{DynamicHeaders: builtinMappings()},
	}

	web := types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: "u-1"})
	automated := types.WithPrincipal(context.Background(), types.Principal{
		Type: types.PrincipalWebUser, ID: "u-1", ActingVia: types.AutomationActingVia("42"),
	})
	external := types.WithPrincipal(context.Background(),
		types.Principal{Type: types.PrincipalAPIExternalUser, ID: "7:alice"})
	embedSession := types.WithPrincipal(context.Background(), types.EmbedSessionPrincipal(7, "ch", "sess"))
	embed := types.WithEmbedVisitorID(embedSession, "visitor-1")
	bound := types.WithPrincipal(context.Background(), types.EmbedUserPrincipal(7, "ch", "visitor-1"))

	caller := func(principalType, id string) http.Header {
		return http.Header{"X-Caller-Type": {principalType}, "X-Caller-Id": {id}}
	}
	cases := map[string]struct {
		ctx  context.Context
		want http.Header
	}{
		"web user": {web, caller("web_user", "u-1")},
		"automation": {automated, http.Header{
			"X-Caller-Type": {"web_user"}, "X-Caller-Id": {"u-1"}, "X-Acting-Via": {"automation:42"},
		}},
		"api external user": {external, caller("api_external_user", "7:alice")},
		// The visitor, not the chat session, as MCP OAuth tokens are keyed.
		"embed visitor": {embed, caller("embed_visitor", "7:ch:visitor-1")},
		// Same ID as the anonymous visitor above: only the type tells them apart.
		"embed user":            {bound, caller("embed_user", "7:ch:visitor-1")},
		"embed without visitor": {embedSession, caller("embed_session", "7:ch:sess")},
		"no caller":             {context.Background(), http.Header{}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			headers, err := manager.DynamicHeaders(tc.ctx, svc, "s1")
			require.NoError(t, err)
			require.Equal(t, tc.want, headers)
		})
	}
	require.Empty(t, src.calls, "built-in values never read session secrets")

	// A shared agent's service belongs to another workspace. It still learns
	// who is calling, but not the caller's session secrets.
	shared := &types.MCPService{Name: "lender", TenantID: 9, AuthConfig: &types.MCPAuthConfig{
		DynamicHeaders: append(builtinMappings(), types.MCPDynamicHeader{
			Header: "X-Scope-Token", Source: types.MCPDynamicHeaderSourceSessionSecret, Name: "scope_token",
		}),
	}}
	src.values = map[string]map[string]string{"s1": {"scope_token": "tok"}}
	headers, err := manager.DynamicHeaders(web, shared, "s1")
	require.NoError(t, err)
	require.Equal(t, http.Header{"X-Caller-Type": {"web_user"}, "X-Caller-Id": {"u-1"}}, headers)
}

func TestDynamicHeadersOmitsConversationIDWithoutASession(t *testing.T) {
	manager := NewMCPManager(nil)
	t.Cleanup(manager.Shutdown)
	svc := &types.MCPService{ID: "svc-1", Name: "chat-aware", TenantID: 7, AuthConfig: &types.MCPAuthConfig{
		DynamicHeaders: []types.MCPDynamicHeader{{
			Header: "X-Conversation-Id", Source: types.MCPDynamicHeaderSourceBuiltin,
			Name: types.MCPBuiltinConversationID,
		}},
	}}
	ctx := types.WithPrincipal(context.Background(), types.Principal{Type: types.PrincipalWebUser, ID: "u-1"})

	headers, err := manager.DynamicHeaders(ctx, svc, "s1")
	require.NoError(t, err)
	require.Len(t, headers.Get("X-Conversation-Id"), 32)

	headers, err = manager.DynamicHeaders(ctx, svc, "")
	require.NoError(t, err)
	require.Empty(t, headers)
}
