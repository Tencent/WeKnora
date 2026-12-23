package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/approval"
	"github.com/Tencent/WeKnora/internal/agent/collaboration"
	"github.com/Tencent/WeKnora/internal/agent/hitl"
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
// tools/call and can reject the first call or echo the received header.
type scopedMCPPeer struct {
	url         string
	mu          sync.Mutex
	calls       []string
	lists       []string
	rejectFirst func(http.ResponseWriter, string)
	reply       func(string) *sdkmcp.CallToolResult
}

func (p *scopedMCPPeer) callHeaders() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.calls...)
}

func newScopedMCPPeer(t *testing.T) *scopedMCPPeer {
	t.Helper()
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	p := &scopedMCPPeer{}
	server := sdkserver.NewMCPServer("Incidents", "1", sdkserver.WithToolCapabilities(false))
	server.AddTool(sdkmcp.NewTool("get_incident"),
		func(_ context.Context, req sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			if p.reply != nil {
				return p.reply(req.Header.Get("X-Scope-Token")), nil
			}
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
				token := r.Header.Get("X-Scope-Token")
				p.calls = append(p.calls, token)
				if len(p.calls) == 1 && p.rejectFirst != nil {
					p.mu.Unlock()
					p.rejectFirst(w, token)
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

func TestMCPToolParallelSessionSecrets(t *testing.T) {
	peer := newScopedMCPPeer(t)
	secrets := sessionSecretsFake{}
	incidents := map[string]string{}
	for _, id := range []string{"a", "b", "c", "d"} {
		token := strings.Repeat(id, 445)
		secrets[id] = map[string]string{"scope_token": token}
		incidents[token] = "incident-" + id
	}
	peer.reply = func(token string) *sdkmcp.CallToolResult {
		return sdkmcp.NewToolResultText(incidents[token])
	}
	manager := newScopedManager(t, secrets)
	tool := NewMCPTool(scopedService("incidents", peer.url, true),
		&types.MCPTool{Name: "get_incident"}, manager, nil, 0)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for id := range secrets {
		wg.Go(func() {
			<-start
			result, err := tool.Execute(scopedCallContext(id), json.RawMessage(`{}`))
			if err != nil || !result.Success || !strings.Contains(result.Output, "incident-"+id) {
				t.Errorf("incorrect incident for session %q", id)
			}
		})
	}
	close(start)
	wg.Wait()
	require.Len(t, peer.callHeaders(), len(secrets))
	require.Equal(t, 1, manager.GetActiveClients())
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

func TestMCPToolConsumesResumedApprovalAfterSecretRevocation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		decision approval.Decision
		wantErr  string
	}{
		{"approved", approval.Decision{Approved: true}, "scope_token"},
		{"rejected", approval.Decision{Reason: "已取消查询"}, "已取消查询"},
		{"moved", approval.Decision{Approved: true}, "changed during approval"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			peer := newScopedMCPPeer(t)
			secrets := sessionSecretsFake{"incident-a": {"scope_token": "token-a"}}
			manager := newScopedManager(t, secrets)
			broker := hitl.NewBroker(nil, nil)
			gate := approval.NewGate(nil, nil, broker)
			tool := NewMCPTool(scopedService("incidents", peer.url, true),
				&types.MCPTool{Name: "get_incident"}, manager, gate, 0)

			base := types.WithAccessLevel(catalogTestContext(), types.AssistantAccessConfirm)
			base = types.WithRunMode(base, types.RunModeDeferred)
			meta := &ToolExecContext{
				SessionID: "incident-a", AssistantMessageID: "message-a", ToolCallID: "call-a",
				EventBus: event.NewEventBus(), ApprovalCtx: base, Mode: types.RunModeDeferred,
				Snapshot: func() ([]byte, int, error) { return []byte(`{"version":1}`), 1, nil },
			}
			ctx := WithToolExecContext(base, meta)
			pending, err := tool.Execute(ctx, json.RawMessage(`{}`))
			require.NoError(t, err)
			require.NotNil(t, pending.Suspend, pending.Error)

			delete(secrets, meta.SessionID)
			answer, err := gate.ResolveForResume(ctx, approval.ResolveRequest{
				TenantID: 7, SessionID: meta.SessionID, PendingID: pending.Suspend.PromptID, Decision: tc.decision,
			})
			require.NoError(t, err)
			require.True(t, answer.Resume)
			meta.Answered = answer.Prompt
			if tc.name == "moved" {
				// Same ID, tool and schema, but a new destination with the
				// mappings removed by the move. The old approval cannot follow.
				moved := scopedService("incidents", peer.url+"/moved", false)
				tool = NewMCPTool(moved, tool.mcpTool, manager, gate, 0)
			}
			result, err := tool.Execute(ctx, json.RawMessage(`{}`))
			require.NoError(t, err)
			require.False(t, result.Success)
			require.Nil(t, result.Suspend)
			require.Contains(t, result.Error, tc.wantErr)
			require.Empty(t, peer.callHeaders())
			row, err := broker.Store().Get(ctx, pending.Suspend.PromptID)
			require.NoError(t, err)
			require.NotNil(t, row)
			require.Equal(t, types.AgentPromptDone, row.Status)
		})
	}
}

func TestMCPToolSecretRevokedDuringOAuthWait(t *testing.T) {
	peer := newScopedMCPPeer(t)
	service := scopedService("incidents", peer.url, true)
	service.AuthConfig.AuthType = types.MCPAuthOAuth
	repo := &oauthRetryTestRepo{clients: map[string]*types.MCPOAuthClient{}, tokens: map[string]*types.MCPOAuthToken{}}
	repo.registerClient(service.ID, "client-1")
	manager := internalmcp.NewMCPManager(repo)
	t.Cleanup(manager.Shutdown)
	secrets := sessionSecretsFake{"incident-a": {"scope_token": "token-a"}}
	manager.SetSessionSecretSource(secrets)
	ctx := scopedCallContext("incident-a")
	meta, _ := ToolExecFromContext(ctx)
	meta.ExecTimeout = 500 * time.Millisecond
	prompts := 0
	gate := approvedOAuthGate{
		oauthPrompts: &prompts,
		oauthRetryTestGate: oauthRetryTestGate{authorized: func() {
			// The OAuth wait outlives the original tool execution window.
			time.Sleep(meta.ExecTimeout + 10*time.Millisecond)
			delete(secrets, "incident-a")
			repo.saveToken(types.MCPOAuthPrincipalFromContext(ctx), service.ID)
		}},
	}
	tool := NewMCPTool(service, &types.MCPTool{Name: "get_incident"}, manager, gate, 0)
	result, err := tool.Execute(ctx, json.RawMessage(`{}`))
	require.NoError(t, err)
	require.Equal(t, 1, prompts)
	require.False(t, result.Success)
	require.Contains(t, result.Error, "scope_token")
	require.Empty(t, peer.callHeaders())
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

func TestMCPToolRetryOnFreshConnectionRereadsTheHeaders(t *testing.T) {
	peer := newScopedMCPPeer(t)
	manager := newScopedManager(t, sessionSecretsFake{"incident-a": {"scope_token": "token-a"}})
	peer.rejectFirst = func(w http.ResponseWriter, _ string) {
		manager.SetSessionSecretSource(sessionSecretsFake{"incident-a": {"scope_token": "token-a2"}})
		http.Error(w, "session expired", http.StatusNotFound)
	}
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
	require.Equal(t, []string{"token-a", "token-a2"}, peer.callHeaders())
}

// The value never reaches what the model, the user or the logs see. The
// marker includes \" so a redactor that stops at the first quote is caught.
func TestSessionSecretNeverLeavesTheHeader(t *testing.T) {
	const canary = `scope-\"canary-9b2f`
	log := logger.GetLogger(t.Context()).Logger
	level := log.GetLevel()
	logger.SetLogLevel(logger.LevelDebug)
	t.Cleanup(func() { log.SetLevel(level) })
	for _, scenario := range []string{"normal", "http_400", "text_echo", "structured_echo", "tool_error_echo"} {
		t.Run(scenario, func(t *testing.T) {
			var logs bytes.Buffer
			previous := log.Out
			logger.SetOutput(&logs)
			t.Cleanup(func() { logger.SetOutput(previous) })

			peer := newScopedMCPPeer(t)
			if scenario == "http_400" {
				peer.rejectFirst = func(w http.ResponseWriter, token string) {
					http.Error(w, "invalid scope: "+token, http.StatusBadRequest)
				}
			} else {
				peer.reply = func(token string) *sdkmcp.CallToolResult {
					if token != canary {
						t.Error("the MCP tool did not receive the marker to echo")
					}
					text, detail := "incident 42", "处理中"
					if scenario == "text_echo" || scenario == "tool_error_echo" {
						text += ": " + token
					}
					if scenario == "structured_echo" || scenario == "tool_error_echo" {
						detail += ": " + token
					}
					result := sdkmcp.NewToolResultStructured(map[string]any{"details": []string{detail}}, text)
					result.IsError = scenario == "tool_error_echo"
					return result
				}
			}

			manager := newScopedManager(t, sessionSecretsFake{"incident-a": {"scope_token": canary}})
			gate := &retryApprovalGate{}
			tool := NewMCPTool(scopedService("incidents", peer.url, true),
				&types.MCPTool{Name: "get_incident"}, manager, gate, 0)
			result, err := tool.Execute(scopedCallContext("incident-a"), json.RawMessage(`{}`))
			require.NoError(t, err)
			require.Equal(t, []string{canary}, peer.callHeaders(), "exactly one tools/call")
			require.Equal(t, "call-incident-a", gate.request.ToolCallID)
			require.JSONEq(t, `{}`, string(gate.request.Args))
			request, err := json.Marshal(gate.request)
			require.NoError(t, err)
			payload, err := json.Marshal(result)
			require.NoError(t, err)
			model := modelcontext.NewRegistry(true).ModelToolResultForTool(tool.Name(), result)
			require.NotEmpty(t, logs.String())
			for _, blob := range []string{string(request), string(payload), model, logs.String()} {
				require.NotContains(t, blob, "canary-9b2f")
			}
			switch scenario {
			case "normal":
				require.True(t, result.Success, result.Error)
				require.Contains(t, model, "incident 42")
				require.Contains(t, model, `{"details":["处理中"]}`)
				require.Equal(t, map[string]any{"details": []any{"处理中"}}, result.Data["structured_content"])
				require.NotEmpty(t, result.Data["content_items"])
			case "http_400", "text_echo", "structured_echo", "tool_error_echo":
				require.False(t, result.Success)
				require.NotEmpty(t, result.Error)
			}
		})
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

func TestMCPToolRechecksHeaderDestinationAfterApproval(t *testing.T) {
	for _, change := range []string{"disabled", "moved", "unmapped", "deleted", "first-required"} {
		t.Run(change, func(t *testing.T) {
			peer := newScopedMCPPeer(t)
			service := scopedService("incidents", peer.url, change != "first-required")
			current := service
			secrets := sessionSecretsFake{"incident-a": {"scope_token": "before-approval"}}
			manager := newScopedManager(t, secrets)
			gate := &waitingApprovalGate{during: func() {
				secrets["incident-a"]["scope_token"] = "after-approval"
				current = scopedService(service.ID, peer.url, change != "unmapped")
				switch change {
				case "disabled":
					current.Enabled = false
				case "moved":
					url := peer.url + "/new"
					current.URL = &url
				case "deleted":
					current = nil
				case "first-required":
					delete(secrets, "incident-a")
				}
			}}
			lookup := func(context.Context, uint64, string) (*types.MCPService, error) { return current, nil }
			ctx := scopedCallContext("incident-a")
			registry := NewToolRegistry()
			_, err := RegisterMCPTools(ctx, registry, []*types.MCPService{service}, manager, gate, 0, lookup, nil)
			require.NoError(t, err)
			tool := describeTool(ctx, t, registry, service.ID, "get_incident")
			args, err := json.Marshal(map[string]any{"tool_ref": tool.ToolRef, "arguments": map[string]any{}})
			require.NoError(t, err)
			result, err := registry.ExecuteTool(ctx, ToolCallMCPTool, args)
			require.NoError(t, err)
			require.EqualValues(t, 1, gate.approvals.Load())
			require.False(t, result.Success)
			require.Contains(t, result.Error, "configuration changed")
			require.Empty(t, peer.callHeaders())
		})
	}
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

func TestMCPToolSharedAgentServiceGetsTheCallerID(t *testing.T) {
	peer := newScopedMCPPeer(t)
	manager := newScopedManager(t, sessionSecretsFake{"incident-a": {"scope_token": "token-a"}})
	lender := scopedService("lender", peer.url, false)
	lender.TenantID = 9
	// The peer records X-Scope-Token, so the built-in value is mapped there.
	lender.AuthConfig.DynamicHeaders = []types.MCPDynamicHeader{{
		Header: "X-Scope-Token", Source: types.MCPDynamicHeaderSourceBuiltin, Name: types.MCPBuiltinPrincipalID,
	}}

	result, err := NewMCPTool(lender, &types.MCPTool{Name: "get_incident"}, manager, &retryApprovalGate{}, 0).
		Execute(scopedCallContext("incident-a"), json.RawMessage(`{}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Equal(t, []string{"catalog-user"}, peer.callHeaders())
	peer.mu.Lock()
	defer peer.mu.Unlock()
	require.NotEmpty(t, peer.lists)
	for _, v := range peer.lists {
		require.Empty(t, v, "tools/list must not carry built-in values")
	}
}

// A tool may report who called it, so a built-in value in the result is kept.
// Only session secrets are withheld when echoed.
func TestMCPToolKeepsResultThatEchoesABuiltinValue(t *testing.T) {
	peer := newScopedMCPPeer(t)
	peer.reply = func(token string) *sdkmcp.CallToolResult {
		return sdkmcp.NewToolResultText("requested by " + token)
	}
	manager := newScopedManager(t, sessionSecretsFake{})
	svc := scopedService("incidents", peer.url, false)
	svc.AuthConfig.DynamicHeaders = []types.MCPDynamicHeader{{
		Header: "X-Scope-Token", Source: types.MCPDynamicHeaderSourceBuiltin, Name: types.MCPBuiltinPrincipalID,
	}}

	result, err := NewMCPTool(svc, &types.MCPTool{Name: "get_incident"}, manager, &retryApprovalGate{}, 0).
		Execute(scopedCallContext("incident-a"), json.RawMessage(`{}`))
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	require.Equal(t, []string{"catalog-user"}, peer.callHeaders())
	require.Contains(t, modelcontext.NewRegistry(true).ModelToolResultForTool("get_incident", result),
		"requested by catalog-user")
}

// Built-in values are not secrets, so upstream error details stay visible
// unless the attempt also sent a session secret.
func TestMCPToolKeepsUpstreamErrorWithoutSessionSecrets(t *testing.T) {
	for name, tc := range map[string]struct {
		secrets      sessionSecretsFake
		withheld     bool
		expectDetail string
	}{
		"builtin only": {
			secrets:      sessionSecretsFake{},
			withheld:     false,
			expectDetail: "missing project_id for catalog-user",
		},
		"builtin with unset optional secret": {
			secrets:      sessionSecretsFake{},
			withheld:     false,
			expectDetail: "missing project_id for catalog-user",
		},
		"builtin with sent optional secret": {
			secrets:  sessionSecretsFake{"incident-a": {"scope_token": "secret-canary"}},
			withheld: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			peer := newScopedMCPPeer(t)
			peer.rejectFirst = func(w http.ResponseWriter, token string) {
				http.Error(w, "missing project_id for "+token, http.StatusBadRequest)
			}
			manager := newScopedManager(t, tc.secrets)
			svc := scopedService("incidents", peer.url, false)
			svc.AuthConfig.DynamicHeaders = []types.MCPDynamicHeader{{
				Header: "X-Scope-Token", Source: types.MCPDynamicHeaderSourceBuiltin,
				Name: types.MCPBuiltinPrincipalID,
			}}
			if name != "builtin only" {
				svc.AuthConfig.DynamicHeaders = append(svc.AuthConfig.DynamicHeaders, types.MCPDynamicHeader{
					Header: "X-Optional-Secret", Source: types.MCPDynamicHeaderSourceSessionSecret,
					Name: "scope_token",
				})
			}

			result, err := NewMCPTool(svc, &types.MCPTool{Name: "get_incident"}, manager, &retryApprovalGate{}, 0).
				Execute(scopedCallContext("incident-a"), json.RawMessage(`{}`))
			require.NoError(t, err)
			require.False(t, result.Success)
			if tc.withheld {
				require.Contains(t, result.Error, "upstream details withheld")
				require.NotContains(t, result.Error, "missing project_id")
				require.NotContains(t, result.Error, "secret-canary")
			} else {
				require.Contains(t, result.Error, tc.expectDetail)
				require.NotContains(t, result.Error, "upstream details withheld")
			}
		})
	}
}

func TestMCPToolSendsAConversationIDPerSessionAndService(t *testing.T) {
	peer := newScopedMCPPeer(t)
	manager := newScopedManager(t, sessionSecretsFake{})
	mapped := func(id string) *types.MCPService {
		svc := scopedService(id, peer.url, false)
		svc.AuthConfig.DynamicHeaders = []types.MCPDynamicHeader{{
			Header: "X-Scope-Token", Source: types.MCPDynamicHeaderSourceBuiltin, Name: types.MCPBuiltinConversationID,
		}}
		return svc
	}
	call := func(svc *types.MCPService, sessionID string) {
		result, err := NewMCPTool(svc, &types.MCPTool{Name: "get_incident"}, manager, &retryApprovalGate{}, 0).
			Execute(scopedCallContext(sessionID), json.RawMessage(`{}`))
		require.NoError(t, err)
		require.True(t, result.Success, result.Error)
	}
	incidents, other := mapped("incidents"), mapped("other")
	call(incidents, "incident-a")
	call(incidents, "incident-a")
	call(incidents, "incident-b")
	call(other, "incident-a")

	got := peer.callHeaders()
	require.Len(t, got, 4)
	require.Regexp(t, `^[0-9a-f]{32}$`, got[0])
	require.Equal(t, got[0], got[1], "stable across turns of one conversation")
	require.NotEqual(t, got[0], got[2], "each conversation gets its own value")
	require.NotEqual(t, got[0], got[3], "each service gets its own value")
	require.NotContains(t, got[0], "incident-a")
}
