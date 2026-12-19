package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/compaction"
	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestAgentDocumentACLStopsModelSubmission(t *testing.T) {
	for _, tc := range []struct {
		name  string
		allow bool
		err   error
	}{
		{name: "authorized", allow: true},
		{name: "revoked"},
		{name: "unavailable", err: errors.New("fixture access unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockChat{responses: []mockResponse{{}}}
			engine := newTestEngine(t, model)
			ctx := types.WithPrincipal(t.Context(), types.Principal{Type: types.PrincipalWebUser, ID: "receiver"})
			ctx = types.WithCaller(ctx, types.Caller{TenantID: 12, UserID: "receiver", Role: types.TenantRoleViewer})
			ctx = types.WithExecutionTenant(ctx, 7)
			engine.SetDocumentAccessChecker(func(checkCtx context.Context, kb, doc string) (bool, error) {
				caller, ok := types.PrincipalFromContext(checkCtx)
				require.True(t, ok)
				require.Equal(t, "receiver", caller.ID)
				callerTenant := types.CallerFromContext(checkCtx).TenantID
				executionTenant, _ := types.TenantIDFromContext(checkCtx)
				require.Equal(t, uint64(12), callerTenant)
				require.Equal(t, uint64(7), executionTenant)
				require.Equal(t, "source-kb", kb)
				require.Equal(t, "source-doc", doc)
				return tc.allow, tc.err
			})
			msgs := engine.appendToolResults(nil, types.AgentStep{ToolCalls: []types.ToolCall{{
				ID: "test-call", Name: agenttools.ToolReadDocument,
				Result: &types.ToolResult{
					Success: true,
					Output:  "fixture passage",
					DocumentSources: []types.ToolDocumentSource{{
						KnowledgeBaseID: "source-kb", KnowledgeID: "source-doc",
					}},
				},
			}}})
			_, err := engine.streamLLMToEventBus(ctx, msgs, &chat.ChatOptions{}, nil)
			if tc.allow {
				require.NoError(t, err)
				require.Equal(t, 1, model.callCount)
			} else {
				require.ErrorContains(t, err, "document access")
				require.Zero(t, model.callCount)
			}
		})
	}
}

func TestAgentDocumentACLCompactionDoesNotSendOrArchiveRevokedEvidence(t *testing.T) {
	model := &summarizerChat{}
	engine := newTestEngine(t, model, withMaxContextTokens(40000), withMaxCompletionTokens(4000))
	allowed := true
	engine.SetDocumentAccessChecker(func(context.Context, string, string) (bool, error) {
		return allowed, nil
	})
	msgs := []chat.Message{
		{Role: "system", Content: "fixture"},
		{Role: "user", Content: "first question", TurnID: "first"},
	}
	msgs = engine.appendToolResults(msgs, types.AgentStep{ToolCalls: []types.ToolCall{{
		ID: "source-call", Name: agenttools.ToolReadDocument,
		Result: &types.ToolResult{
			Success: true, Output: strings.Repeat("fixture passage ", 6000),
			DocumentSources: []types.ToolDocumentSource{{KnowledgeBaseID: "source-kb", KnowledgeID: "source-doc"}},
		},
	}}})
	msgs = append(msgs, chat.Message{Role: "user", Content: "next question", TurnID: "next"})
	ctx := t.Context()
	_, err := engine.compactor.Compact(ctx, msgs, compaction.ReasonThreshold)
	require.NoError(t, err)
	require.Positive(t, model.calls)
	allowed = false
	initialCalls := model.calls
	result, err := engine.compactor.Compact(ctx, msgs, compaction.ReasonThreshold)
	require.ErrorIs(t, err, errAgentDocumentAccess)
	require.Nil(t, result)
	require.Equal(t, initialCalls, model.calls)
}

func TestAgentDocumentACLRechecksSuspendedRound(t *testing.T) {
	source := types.ToolDocumentSource{KnowledgeBaseID: "source-kb", KnowledgeID: "source-doc"}
	for _, mode := range []string{"granted", "revoked", "legacy", "legacy conversation"} {
		t.Run(mode, func(t *testing.T) {
			legacy := mode == "legacy" || mode == "legacy conversation"
			toolName := agenttools.ToolReadDocument
			if mode == "legacy conversation" {
				toolName = agenttools.ToolSearchConversations
			}
			previous := newSuspendFixture(t, toolName, false)
			previous.engine.EnableSuspension(json.RawMessage(`{"agent_id":"a1"}`))
			previous.engine.toolRegistry = agenttools.NewToolRegistry()
			previous.engine.toolRegistry.RegisterTool(&agentDocumentEvidenceFixture{
				BaseTool: previous.first.BaseTool, source: source,
			})
			previous.engine.toolRegistry.RegisterTool(previous.blocked)
			previous.engine.toolRegistry.RegisterTool(previous.after)
			if !legacy {
				previous.engine.SetDocumentAccessChecker(func(context.Context, string, string) (bool, error) {
					return true, nil
				})
			}
			require.NotNil(t, previous.run(t).Suspended)
			require.NoError(t, previous.blocked.err)
			data := previous.blocked.snapshot
			snapshot, err := DecodeRunSnapshot(data)
			require.NoError(t, err)
			if legacy {
				require.Nil(t, snapshot.DocumentSources)
			} else {
				require.Equal(t, []types.ToolDocumentSource{source}, snapshot.DocumentSources)
			}

			f := newSuspendFixture(t, "first_tool", false)
			model := f.engine.chatModel.(*mockChat)
			model.responses = []mockResponse{{chunks: []types.StreamResponse{{
				ResponseType: types.ResponseTypeAnswer, Content: "ready", Done: true, FinishReason: "stop",
			}}}}
			f.engine.SetDocumentAccessChecker(func(_ context.Context, kb, doc string) (bool, error) {
				require.Equal(t, source, types.ToolDocumentSource{KnowledgeBaseID: kb, KnowledgeID: doc})
				return mode == "granted", nil
			})
			state, err := f.engine.Resume(t.Context(), "sess-1", "msg-1", nil, data, answeredPrompt("call-b"))
			if mode == "granted" {
				require.NoError(t, err)
				require.Equal(t, "ready", state.FinalAnswer)
				require.Equal(t, 1, model.callCount)
				return
			}
			require.ErrorIs(t, err, errAgentDocumentAccess)
			require.Zero(t, model.callCount)
			require.Nil(t, f.blocked.answered)
		})
	}
}

type agentDocumentEvidenceFixture struct {
	agenttools.BaseTool
	source types.ToolDocumentSource
}

func (f *agentDocumentEvidenceFixture) Execute(context.Context, json.RawMessage) (*types.ToolResult, error) {
	return &types.ToolResult{
		Success:         true,
		Output:          "fixture document",
		DocumentSources: []types.ToolDocumentSource{f.source},
	}, nil
}
