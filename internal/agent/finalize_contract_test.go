package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestFinalSynthesisCompletionContract(t *testing.T) {
	for _, tc := range []struct {
		name      string
		chunks    []types.StreamResponse
		answer    string
		wantError bool
		truncated bool
	}{
		{name: "empty", chunks: finalSynthesisContractChunks("", "stop"), wantError: true},
		{name: "whitespace", chunks: finalSynthesisContractChunks(" \n\t", "stop"), wantError: true},
		{
			name: "inline_think_only", chunks: finalSynthesisContractChunks("<think>hidden</think>", "stop"),
			wantError: true,
		},
		{name: "unclosed_think", chunks: finalSynthesisContractChunks("<think>hidden", "stop"), wantError: true},
		{name: "split_think", chunks: []types.StreamResponse{
			{ResponseType: types.ResponseTypeAnswer, Content: "<thi"},
			{
				ResponseType: types.ResponseTypeAnswer, Content: "nk>hidden</think>Visible", Done: true,
				FinishReason: "stop", Usage: &types.TokenUsage{TotalTokens: 7},
			},
		}, answer: "Visible"},
		{name: "normal", chunks: finalSynthesisContractChunks("Visible", "stop"), answer: "Visible"},
		{
			name: "length", chunks: finalSynthesisContractChunks("Partial", "length"),
			answer: "Partial", truncated: true,
		},
		{
			name: "max_tokens", chunks: finalSynthesisContractChunks("Partial", "max_tokens"),
			answer: "Partial", truncated: true,
		},
		{
			name: "max_output_tokens", chunks: finalSynthesisContractChunks("Partial", "max_output_tokens"),
			answer: "Partial", truncated: true,
		},
		{name: "terminal_then_stream_error", chunks: []types.StreamResponse{
			{
				ResponseType: types.ResponseTypeAnswer, Content: "Partial", Done: true,
				Usage: &types.TokenUsage{TotalTokens: 7},
			},
			{ResponseType: types.ResponseTypeError, Content: "transport lost"},
		}, wantError: true},
		{
			name: "incomplete", chunks: finalSynthesisContractChunks("Partial", types.FinishReasonIncomplete),
			wantError: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &mockChat{responses: []mockResponse{{chunks: tc.chunks}}}
			engine := newTestEngine(t, model)
			engine.config.MaxIterations = 0 // Exercise the actual max-iteration caller without another model call.
			state := &types.AgentState{
				CurrentRound: 3, TurnUsage: types.TokenUsage{TotalTokens: 5},
				RoundSteps: []types.AgentStep{{Iteration: 2, Thought: "Prior verified tool round"}},
			}
			var content strings.Builder
			var terminals []event.AgentFinalAnswerData
			engine.eventBus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
				data := evt.Data.(event.AgentFinalAnswerData)
				content.WriteString(data.Content)
				if data.Done {
					terminals = append(terminals, data)
				}
				return nil
			})
			_, err := engine.executeLoop(context.Background(), state, "question", emptyMessages(), nil, "s", "m")
			require.Equal(t, 1, model.callCount, "ambiguous/invalid completion must never trigger a second paid call")
			require.Equal(t, 12, state.TurnUsage.TotalTokens, "retain reported usage even on failed synthesis")
			require.Equal(t, "Prior verified tool round", state.RoundSteps[0].Thought)
			if tc.wantError {
				require.Error(t, err)
				require.False(t, state.IsComplete)
				require.Empty(t, state.FinalAnswer)
				require.Empty(t, terminals, "failed synthesis must not emit successful terminal marker")
				require.Len(t, state.RoundSteps, 1)
				return
			}
			require.NoError(t, err)
			require.True(t, state.IsComplete)
			require.Equal(t, tc.answer, state.FinalAnswer)
			require.Equal(t, tc.answer, content.String(), "streamed visible text appears exactly once")
			require.Len(t, terminals, 1)
			require.Equal(t, tc.truncated, terminals[0].Truncated)
			if tc.truncated {
				require.Len(t, state.RoundSteps, 2)
				step := state.RoundSteps[1]
				require.True(t, step.Truncated)
				require.Equal(t, tc.answer, step.Thought)
				require.Empty(t, step.ToolCalls)
				require.Equal(t, state.CurrentRound, step.Iteration)
			}
		})
	}
}

func finalSynthesisContractChunks(content, finish string) []types.StreamResponse {
	return []types.StreamResponse{{
		ResponseType: types.ResponseTypeAnswer, Content: content, Done: true,
		FinishReason: finish, Usage: &types.TokenUsage{TotalTokens: 7},
	}}
}

func TestFinalSynthesisFailurePreservesSettlementLifecycle(t *testing.T) {
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
		{
			ResponseType: types.ResponseTypeAnswer, Content: "Partial", Done: true,
			Usage: &types.TokenUsage{TotalTokens: 7},
		},
		{ResponseType: types.ResponseTypeError, Content: "transport lost"},
	}}}}
	engine := newTestEngine(t, model)
	engine.config.MaxIterations = 0
	state := &types.AgentState{
		TurnUsage:  types.TokenUsage{TotalTokens: 5},
		RoundSteps: []types.AgentStep{{Iteration: 2, Thought: "Prior verified tool round"}},
	}
	var closures []event.AgentCompleteData
	engine.eventBus.On(event.EventAgentComplete, func(_ context.Context, evt event.Event) error {
		closures = append(closures, evt.Data.(event.AgentCompleteData))
		return nil
	})
	_, err := engine.executeLoop(context.Background(), state, "question", emptyMessages(), nil, "s", "m")
	require.Error(t, err)
	require.False(t, state.IsComplete)
	require.Equal(t, 1, model.callCount)
	// This retained lifecycle event persists prior history/usage on error or cancellation.
	// It is distinct from successful answer Done, which the contract above forbids on failure.
	require.Len(t, closures, 1)
	require.Empty(t, closures[0].FinalAnswer)
	require.Equal(t, state.RoundSteps, closures[0].AgentSteps)
	usage, ok := closures[0].Usage.(*types.TokenUsage)
	require.True(t, ok)
	require.NotNil(t, usage)
	require.Equal(t, 12, usage.TotalTokens)
}
