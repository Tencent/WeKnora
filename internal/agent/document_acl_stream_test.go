package agent

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type documentACLStreamModel struct {
	mockChat
	streamContext context.Context
}

func (m *documentACLStreamModel) ChatStream(
	ctx context.Context,
	messages []chat.Message,
	opts *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	m.streamContext = ctx
	return m.mockChat.ChatStream(ctx, messages, opts)
}

func TestAgentStreamDocumentACLRevocationStopsOutput(t *testing.T) {
	for _, synthesis := range []bool{false, true} {
		name := "reasoning round"
		if synthesis {
			name = "final synthesis"
		}
		t.Run(name, func(t *testing.T) {
			model := &documentACLStreamModel{
				mockChat: mockChat{responses: []mockResponse{{chunks: []types.StreamResponse{
					{ResponseType: types.ResponseTypeAnswer, Content: "Allowed prefix. "},
					{ResponseType: types.ResponseTypeThinking, Content: "Discarded reasoning"},
					{
						ResponseType: types.ResponseTypeAnswer,
						Content:      "Discarded answer",
						Done:         true,
						FinishReason: "stop",
					},
				}}}},
			}
			engine := newTestEngine(t, model)
			allowed := true
			engine.SetDocumentAccessChecker(func(context.Context, string, string) (bool, error) {
				return allowed, nil
			})
			engine.recordDocumentSources(&types.ToolResult{DocumentSources: []types.ToolDocumentSource{
				{KnowledgeBaseID: "fixture-kb", KnowledgeID: "fixture-doc"},
			}})
			var answers, reasoning []string
			engine.eventBus.On(event.EventAgentFinalAnswer, func(_ context.Context, ev event.Event) error {
				data := ev.Data.(event.AgentFinalAnswerData)
				if data.Content != "" {
					answers = append(answers, data.Content)
					allowed = false
				}
				return nil
			})
			engine.eventBus.On(event.EventAgentThought, func(_ context.Context, ev event.Event) error {
				data := ev.Data.(event.AgentThoughtData)
				if data.Content != "" {
					reasoning = append(reasoning, data.Content)
				}
				return nil
			})
			state := &types.AgentState{
				RoundSteps: []types.AgentStep{{ToolCalls: []types.ToolCall{{ID: "fixture-call"}}}},
			}
			messages := []chat.Message{{Role: "user", Content: "Fixture question"}}
			var err error
			if synthesis {
				err = engine.synthesizeFinalAnswer(t.Context(), "Fixture question", state, "fixture-session", messages)
			} else {
				_, err = engine.callLLMWithRetry(
					t.Context(),
					&messages,
					nil,
					state,
					"Fixture question",
					1,
					"fixture-session",
				)
			}
			require.ErrorIs(t, err, errAgentDocumentAccess)
			require.False(t, state.IsComplete)
			require.Empty(t, state.FinalAnswer)
			require.Equal(t, []string{"Allowed prefix. "}, answers)
			require.Empty(t, reasoning)
			require.Equal(t, 1, model.callCount)
			require.ErrorIs(t, model.streamContext.Err(), context.Canceled)
		})
	}
}
