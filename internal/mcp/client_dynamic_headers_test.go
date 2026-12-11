package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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
	mu   sync.Mutex
	seen map[string][]string
}

func (r *headerRecorder) wrap(t *testing.T, legacy bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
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
			r.mu.Unlock()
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
			_, err = c.CallTool(ctx, "echo", map[string]interface{}{}, first)
			require.NoError(t, err)
			_, err = c.ListTools(ctx)
			require.NoError(t, err)
			_, err = c.CallTool(ctx, "echo", map[string]interface{}{}, http.Header{"X-Scope-Token": {"session-b"}})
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
