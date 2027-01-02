package agent

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/modelgov"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestBudgetRoutedStream(t *testing.T) {
	model := &mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{{
		ResponseType: types.ResponseTypeError,
		StreamCause:  modelgov.ErrBudget,
		Content:      modelgov.ErrBudget.Error(),
		NoReplay:     true,
		Done:         true,
		FinishReason: types.FinishReasonIncomplete,
	}}}}}
	engine := newTestEngine(t, model)
	msgs := emptyMessages()
	_, err := engine.callLLMWithRetry(t.Context(), &msgs, nil, &types.AgentState{}, "hello", 1, "s")
	require.ErrorIs(t, err, modelgov.ErrBudget)
	require.Equal(t, 1, model.callCount)
}

type synthesisBudgetChat struct {
	*mockChat
	attempts int
}

func (m *synthesisBudgetChat) ChatStream(
	ctx context.Context, msgs []chat.Message, opts *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	m.attempts++
	if m.attempts > 1 {
		return nil, modelgov.ErrBudget
	}
	return m.mockChat.ChatStream(ctx, msgs, opts)
}

func TestBudgetFinalSynthesis(t *testing.T) {
	first := types.StreamResponse{ResponseType: types.ResponseTypeError, Content: "invalid request", Done: true}
	model := &synthesisBudgetChat{mockChat: &mockChat{
		responses: []mockResponse{{chunks: []types.StreamResponse{first}}},
	}}
	engine := newTestEngine(t, model)
	state := &types.AgentState{RoundSteps: []types.AgentStep{{ToolCalls: []types.ToolCall{{}}}}}
	msgs := emptyMessages()
	_, err := engine.callLLMWithRetry(t.Context(), &msgs, nil, state, "hello", 1, "s")
	require.Equal(t, 2, model.attempts)
	require.ErrorIs(t, err, modelgov.ErrBudget)
}
