package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/approval"
	"github.com/Tencent/WeKnora/internal/agent/collaboration"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/logger"
	internalmcp "github.com/Tencent/WeKnora/internal/mcp"
	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	sdkmcp "github.com/mark3labs/mcp-go/mcp"
	sdkserver "github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/require"
)

// sessionSecretsFake serves session secrets by session ID. Every session
// belongs to workspace 7, the workspace of scopedService.
type sessionSecretsFake map[string]map[string]string

func (f sessionSecretsFake) SessionSecrets(
	_ context.Context, tenantID uint64, sessionID string, names []string,
) (map[string]string, error) {
	out := map[string]string{}
	if tenantID != 7 {
		return out, nil
	}
	for _, name := range names {
		if v, ok := f[sessionID][name]; ok {
			out[name] = v
		}
	}
	return out, nil
}

// scopedMCPPeer is an MCP server that records the X-Scope-Token of each
// tools/call and can reject the first call as an expired session.
type scopedMCPPeer struct {
	url       string
	mu        sync.Mutex
	calls     []string
	lists     []string
	expireOne bool
}

func (p *scopedMCPPeer) callHeaders() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.calls...)
}

func newScopedMCPPeer(t *testing.T) *scopedMCPPeer {
	t.Helper()
	p := &scopedMCPPeer{}
	server := sdkserver.NewMCPServer("Incidents", "1", sdkserver.WithToolCapabilities(false))
	server.AddTool(sdkmcp.NewTool("get_incident"),
		func(context.Context, sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			return sdkmcp.NewToolResultText("incident 42"), nil
		})
	transport := sdkserver.NewStreamableHTTPServer(server, sdkserver.WithDisableStreaming(true))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var msg struct {
				Method string `json:"method"`
			}
			_ = json.Unmarshal(body, &msg)
			p.mu.Lock()
			switch msg.Method {
			case "tools/call":
				p.calls = append(p.calls, r.Header.Get("X-Scope-Token"))
				if p.expireOne {
					p.expireOne = false
					p.mu.Unlock()
					http.Error(w, "session expired", http.StatusNotFound)
					return
				}
			case "tools/list":
				p.lists = append(p.lists, r.Header.Get("X-Scope-Token"))
			}
			p.mu.Unlock()
		}
		transport.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)
	p.url = upstream.URL
	return p
}

func scopedService(id, url string, mapped bool) *types.MCPService {
	svc := &types.MCPService{
		ID: id, Name: id, TenantID: 7, Enabled: true, URL: &url,
		TransportType: types.MCPTransportHTTPStreamable, AuthConfig: &types.MCPAuthConfig{},
	}
	if mapped {
		svc.AuthConfig.DynamicHeaders = []types.MCPDynamicHeader{{
			Header: "X-Scope-Token", Source: types.MCPDynamicHeaderSourceSessionSecret,
			Name: "scope_token", Required: true,
		}}
	}
	return svc
}

func newScopedManager(t *testing.T, secrets sessionSecretsFake) *internalmcp.MCPManager {
	t.Helper()
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	manager := internalmcp.NewMCPManager(nil)
	t.Cleanup(manager.Shutdown)
	manager.SetSessionSecretSource(secrets)
	return manager
}

func scopedCallContext(sessionID string) context.Context {
	ctx := catalogTestContext()
	return WithToolExecContext(ctx, &ToolExecContext{
		SessionID: sessionID, EventBus: event.NewEventBus(), ToolCallID: "call-" + sessionID, ApprovalCtx: ctx,
	})
}

func TestMCPToolSendsTheSessionSecretOfEachSession(t *testing.T) {
	peer := newScopedMCPPeer(t)
	manager := newScopedManager(t, sessionSecretsFake{
		"incident-a": {"scope_token": "token-a"},
		"incident-b": {"scope_token": "token-b"},
	})
	gate := &retryApprovalGate{}
	mapped := NewMCPTool(scopedService("incidents", peer.url, true),
		&types.MCPTool{Name: "get_incident"}, manager, gate, 0)
	plain := NewMCPTool(scopedService("plain", peer.url, false),
		&types.MCPTool{Name: "get_incident"}, manager, gate, 0)

	for _, session := range []string{"incident-a", "incident-b", "incident-a"} {
		result, err := mapped.Execute(scopedCallContext(session), json.RawMessage(`{}`))
		require.NoError(t, err)
		require.True(t, result.Success, result.Error)
	}
	result, err := plain.Execute(scopedCallContext("incident-a"), json.RawMessage(`{}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)

	require.Equal(t, []string{"token-a", "token-b", "token-a", ""}, peer.callHeaders(),
		"each call carries its own session's secret; an unmapped service gets none")
	for _, v := range peer.lists {
		require.Empty(t, v)
	}
	require.Equal(t, 2, manager.GetActiveClients(), "one connection per service, not per session")
	require.EqualValues(t, 4, gate.approvals.Load())
}

// A required secret that is missing fails the call before the user is asked
// to approve it and before the server is contacted. A forked conversation is
// a new session and has no secrets until its integration sets them.
func TestMCPToolRequiredSessionSecretMissingFailsBeforeApproval(t *testing.T) {
	peer := newScopedMCPPeer(t)
	manager := newScopedManager(t, sessionSecretsFake{"incident-a": {"scope_token": "token-a"}})
	gate := &retryApprovalGate{}
	tool := NewMCPTool(scopedService("incidents", peer.url, true),
		&types.MCPTool{Name: "get_incident"}, manager, gate, 0)

	result, err := tool.Execute(scopedCallContext("forked-from-a"), json.RawMessage(`{}`))
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Contains(t, result.Error, "scope_token")
	require.Zero(t, gate.approvals.Load())
	require.Empty(t, peer.callHeaders())
	require.Zero(t, manager.GetActiveClients(), "no connection is opened for a call that cannot run")
}

// A delegated sub-agent runs in its own session, which the integration never
// sees, so it reads the secrets of the conversation that delegated to it.
func TestMCPToolDelegatedChildReadsTheRootSessionSecrets(t *testing.T) {
	peer := newScopedMCPPeer(t)
	manager := newScopedManager(t, sessionSecretsFake{
		"root":  {"scope_token": "root-token"},
		"child": {"scope_token": "child-token"},
	})
	tool := NewMCPTool(scopedService("incidents", peer.url, true),
		&types.MCPTool{Name: "get_incident"}, manager, &retryApprovalGate{}, 0)

	scope := collaboration.Scope{TenantID: 7, UserID: "u", SessionID: "root", ID: "root-message"}
	ctx := collaboration.WithBinding(scopedCallContext("child"),
		&collaboration.Binding{Scope: scope, Child: &collaboration.Work{Scope: scope}})
	result, err := tool.Execute(ctx, json.RawMessage(`{}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)

	// The parent itself holds a binding without Child and uses its own session.
	parent := collaboration.WithBinding(scopedCallContext("root"), &collaboration.Binding{Scope: scope})
	result, err = tool.Execute(parent, json.RawMessage(`{}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)

	require.Equal(t, []string{"root-token", "root-token"}, peer.callHeaders())
}

// The retry on a fresh connection is a second tools/call and carries the
// same headers.
func TestMCPToolRetryOnFreshConnectionKeepsTheHeaders(t *testing.T) {
	peer := newScopedMCPPeer(t)
	peer.expireOne = true
	manager := newScopedManager(t, sessionSecretsFake{"incident-a": {"scope_token": "token-a"}})
	service := scopedService("incidents", peer.url, true)
	ctx := scopedCallContext("incident-a")
	registry := NewToolRegistry()
	_, err := RegisterMCPTools(ctx, registry, []*types.MCPService{service}, manager, &retryApprovalGate{}, 0, nil, nil)
	require.NoError(t, err)
	tool := describeTool(ctx, t, registry, service.ID, "get_incident")
	args, err := json.Marshal(map[string]any{"tool_ref": tool.ToolRef, "arguments": map[string]any{}})
	require.NoError(t, err)

	result, err := registry.ExecuteTool(ctx, ToolCallMCPTool, args)
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Equal(t, []string{"token-a", "token-a"}, peer.callHeaders())
}

// The value never reaches what the model, the user or the logs see. The
// marker includes \" so a redactor that stops at the first quote is caught.
func TestSessionSecretNeverLeavesTheHeader(t *testing.T) {
	const canary = `scope-\"canary-9b2f`
	var logs bytes.Buffer
	logger.SetOutput(&logs)
	t.Cleanup(func() { logger.SetOutput(os.Stdout) })

	peer := newScopedMCPPeer(t)
	manager := newScopedManager(t, sessionSecretsFake{"incident-a": {"scope_token": canary}})
	gate := &retryApprovalGate{}
	tool := NewMCPTool(scopedService("incidents", peer.url, true),
		&types.MCPTool{Name: "get_incident"}, manager, gate, 0)

	ctx := scopedCallContext("incident-a")
	meta, _ := ToolExecFromContext(ctx)
	var events []string
	var mu sync.Mutex
	for _, kind := range []event.EventType{event.EventAgentPromptRequired, event.EventAgentPromptResolved} {
		meta.EventBus.On(kind, func(_ context.Context, evt event.Event) error {
			raw, _ := json.Marshal(evt.Data)
			mu.Lock()
			events = append(events, string(raw))
			mu.Unlock()
			return nil
		})
	}
	result, err := tool.Execute(ctx, json.RawMessage(`{}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Equal(t, []string{canary}, peer.callHeaders(), "the value does reach the server")

	failed, err := tool.Execute(scopedCallContext("incident-b"), json.RawMessage(`{}`))
	require.NoError(t, err)
	require.False(t, failed.Success)

	data, _ := json.Marshal(result.Data)
	request := gate.request
	request.EventBus = nil
	approval, _ := json.Marshal(request)
	model := modelcontext.NewRegistry(true)
	mu.Lock()
	blobs := append([]string{
		result.Output, result.Error, string(data), failed.Error, string(approval), logs.String(),
		model.ModelToolResultForTool(tool.Name(), result), model.ModelToolResultForTool(tool.Name(), failed),
	}, events...)
	mu.Unlock()
	for _, blob := range blobs {
		require.False(t, strings.Contains(blob, "canary-9b2f"), "secret leaked into %q", blob)
	}
}

// A shared agent runs MCP services of the workspace that shared it. The
// borrowing session's secrets must not reach them, even when that workspace
// maps the same secret name.
func TestMCPToolSharedAgentServiceGetsNoSessionSecret(t *testing.T) {
	peer := newScopedMCPPeer(t)
	manager := newScopedManager(t, sessionSecretsFake{"incident-a": {"scope_token": "token-a"}})
	gate := &retryApprovalGate{}
	required := scopedService("lender", peer.url, true)
	required.TenantID = 9
	optional := scopedService("lender-optional", peer.url, true)
	optional.TenantID = 9
	optional.AuthConfig.DynamicHeaders[0].Required = false

	result, err := NewMCPTool(required, &types.MCPTool{Name: "get_incident"}, manager, gate, 0).
		Execute(scopedCallContext("incident-a"), json.RawMessage(`{}`))
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Contains(t, result.Error, "scope_token")
	require.Zero(t, gate.approvals.Load())
	require.Empty(t, peer.callHeaders())

	result, err = NewMCPTool(optional, &types.MCPTool{Name: "get_incident"}, manager, gate, 0).
		Execute(scopedCallContext("incident-a"), json.RawMessage(`{}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Equal(t, []string{""}, peer.callHeaders())
}

// waitingApprovalGate runs during before approving, as a user answer that
// arrives after the integration changed the session's secrets would.
type waitingApprovalGate struct {
	retryApprovalGate
	during func()
}

func (g *waitingApprovalGate) RequestAndWait(
	ctx context.Context, request approval.PendingRequest,
) (approval.Decision, error) {
	g.during()
	return g.retryApprovalGate.RequestAndWait(ctx, request)
}

// Secrets are read again after an approval wait, so a secret deleted or
// rotated while the user was deciding is not sent.
func TestMCPToolRereadsSessionSecretsAfterApproval(t *testing.T) {
	for name, change := range map[string]struct {
		during func(sessionSecretsFake)
		want   []string
	}{
		"deleted": {during: func(f sessionSecretsFake) { delete(f["incident-a"], "scope_token") }},
		"rotated": {
			during: func(f sessionSecretsFake) { f["incident-a"]["scope_token"] = "token-a2" },
			want:   []string{"token-a2"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			peer := newScopedMCPPeer(t)
			secrets := sessionSecretsFake{"incident-a": {"scope_token": "token-a"}}
			manager := newScopedManager(t, secrets)
			gate := &waitingApprovalGate{during: func() { change.during(secrets) }}
			tool := NewMCPTool(scopedService("incidents", peer.url, true),
				&types.MCPTool{Name: "get_incident"}, manager, gate, 0)

			result, err := tool.Execute(scopedCallContext("incident-a"), json.RawMessage(`{}`))
			require.NoError(t, err)
			require.EqualValues(t, 1, gate.approvals.Load())
			require.Equal(t, change.want, peer.callHeaders())
			if change.want == nil {
				require.False(t, result.Success)
				require.Contains(t, result.Error, "scope_token")
				require.Zero(t, manager.GetActiveClients(), "the server is not contacted")
			} else {
				require.True(t, result.Success, result.Error)
			}
		})
	}
}
