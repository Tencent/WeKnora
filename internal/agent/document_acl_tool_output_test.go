package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestAgentDocumentToolPublicationChecksResult(t *testing.T) {
	for _, scenario := range []struct {
		name    string
		allowed bool
		err     error
		sources []types.ToolDocumentSource
		visible bool
	}{
		{name: "granted", allowed: true, sources: []types.ToolDocumentSource{
			{KnowledgeBaseID: "kb", KnowledgeID: "doc"},
		}, visible: true},
		{name: "revoked", sources: []types.ToolDocumentSource{{KnowledgeBaseID: "kb", KnowledgeID: "doc"}}},
		{name: "unavailable", sources: []types.ToolDocumentSource{
			{KnowledgeBaseID: "kb", KnowledgeID: "doc"},
		}, err: errors.New("fixture lookup failed")},
		{name: "unproven", allowed: true},
		{name: "empty scope", sources: []types.ToolDocumentSource{}, visible: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			engine := newTestEngine(t, &mockChat{})
			engine.toolRegistry = agenttools.NewToolRegistry()
			engine.SetDocumentAccessChecker(func(ctx context.Context, kb, id string) (bool, error) {
				require.Equal(t, "receiver", types.CallerFromContext(ctx).UserID)
				require.Equal(t, "kb", kb)
				require.Equal(t, "doc", id)
				return scenario.allowed, scenario.err
			})
			result := &types.ToolResult{
				Success: true, Output: "fixture output", Data: map[string]any{
					"count": 0,
				}, DocumentSources: scenario.sources,
			}
			engine.toolRegistry.RegisterTool(&orderedTestTool{
				BaseTool: agenttools.NewBaseTool(
					agenttools.ToolSearchKnowledge,
					"",
					json.RawMessage(`{"type":"object"}`),
				),
				run: func(context.Context) *types.ToolResult { return result },
			})
			var resultEvents []event.AgentToolResultData
			var actions []event.AgentActionData
			engine.eventBus.On(event.EventAgentToolResult, func(_ context.Context, ev event.Event) error {
				resultEvents = append(resultEvents, ev.Data.(event.AgentToolResultData))
				return nil
			})
			engine.eventBus.On(event.EventAgentTool, func(_ context.Context, ev event.Event) error {
				actions = append(actions, ev.Data.(event.AgentActionData))
				return nil
			})
			ctx := types.WithCaller(t.Context(), types.Caller{TenantID: 10, UserID: "receiver"})
			step := &types.AgentStep{}
			suspension := engine.executeSingleToolCall(ctx, types.LLMToolCall{
				ID: "call", Function: types.FunctionCall{Name: agenttools.ToolSearchKnowledge, Arguments: "{}"},
			}, 0, step, 0, 1, "session", "message")
			require.Nil(t, suspension)
			require.Len(t, resultEvents, 1)
			require.Len(t, actions, 1)
			require.Len(t, step.ToolCalls, 1)
			got := step.ToolCalls[0].Result
			require.Equal(t, scenario.visible, resultEvents[0].Success)
			require.Equal(t, scenario.visible, actions[0].Success)
			if scenario.visible {
				require.Equal(t, result.Output, resultEvents[0].Output)
				require.Equal(t, result.Output, actions[0].ToolOutput)
				require.Same(t, result, got)
				return
			}
			require.Equal(t, errAgentDocumentAccess.Error(), resultEvents[0].Error)
			require.Empty(t, resultEvents[0].Output)
			require.Empty(t, resultEvents[0].Data)
			require.Empty(t, actions[0].ToolOutput)
			require.False(t, got.Success)
			require.Empty(t, got.Output)
			require.Empty(t, got.Data)
			require.Empty(t, got.DocumentSources)
			require.True(t, result.Success, "redaction preserves the original object")
		})
	}
}

func TestAgentDocumentToolPublicationChecksParallelSnapshot(t *testing.T) {
	f := newSuspendFixture(t, agenttools.ToolReadDocument, true)
	f.engine.EnableSuspension(json.RawMessage(`{"agent_id":"fixture"}`))
	source := types.ToolDocumentSource{KnowledgeBaseID: "kb", KnowledgeID: "doc"}
	allowed := true
	f.engine.SetDocumentAccessChecker(func(context.Context, string, string) (bool, error) {
		return allowed, nil
	})
	f.engine.toolRegistry = agenttools.NewToolRegistry()
	f.engine.toolRegistry.RegisterTool(&agentDocumentEvidenceFixture{
		BaseTool: f.first.BaseTool, source: source,
	})
	// A serial barrier runs after the parallel reader returns but before its
	// result is published. The barrier represents waiting for user approval.
	f.engine.toolRegistry.RegisterTool(&orderedTestTool{
		BaseTool: f.blocked.BaseTool,
		run: func(ctx context.Context) *types.ToolResult {
			allowed = false
			result, err := f.blocked.Execute(ctx, nil)
			require.NoError(t, err)
			return result
		},
	})
	f.engine.toolRegistry.RegisterTool(f.after)

	state := f.run(t)
	require.NotNil(t, state.Suspended)
	require.NoError(t, f.blocked.err)
	snapshot, err := DecodeRunSnapshot(f.blocked.snapshot)
	require.NoError(t, err)
	require.Empty(t, snapshot.DocumentSources)
	require.Len(t, snapshot.PendingRound.Step.ToolCalls, 1)
	require.Len(t, state.SuspendedStep.ToolCalls, 1)
	for _, call := range []types.ToolCall{snapshot.PendingRound.Step.ToolCalls[0], state.SuspendedStep.ToolCalls[0]} {
		require.False(t, call.Result.Success)
		require.Equal(t, errAgentDocumentAccess.Error(), call.Result.Error)
		require.Empty(t, call.Result.Output)
	}
	require.NotContains(t, string(f.blocked.snapshot), "fixture document")
}

func TestAgentDocumentToolPublicationRefusesStaleCompletedSnapshot(t *testing.T) {
	engine := newTestEngine(t, &mockChat{})
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.EnableSuspension(nil)
	engine.SetDocumentAccessChecker(func(context.Context, string, string) (bool, error) {
		return false, nil
	})
	result := &types.ToolResult{
		Success: true, Output: "fixture document",
		DocumentSources: []types.ToolDocumentSource{{KnowledgeBaseID: "kb", KnowledgeID: "doc"}},
	}
	engine.beginTurn("fixture request", nil, &types.AgentState{RoundSteps: []types.AgentStep{{
		ToolCalls: []types.ToolCall{{Name: agenttools.ToolReadDocument, Result: result}},
	}}})
	engine.recordDocumentSources(result)
	engine.beginRound(types.AgentStep{}, []types.LLMToolCall{{ID: "pending"}})
	data, _, err := engine.snapshotFunc(t.Context(), 0, "pending")()
	require.ErrorIs(t, err, errAgentDocumentAccess)
	require.Nil(t, data)
}
