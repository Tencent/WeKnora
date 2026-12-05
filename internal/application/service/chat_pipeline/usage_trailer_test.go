package chatpipeline

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestStreamKeepsUsageTrailerAfterFinish(t *testing.T) {
	bus := &syncEventBus{}
	usage := &types.TokenUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 20, CacheReadTokens: 7}
	model := &openStreamChat{closeStream: true, chunks: []types.StreamResponse{
		{ResponseType: types.ResponseTypeAnswer, Content: "answer"},
		{ResponseType: types.ResponseTypeAnswer, Done: true, FinishReason: "length"},
		{ResponseType: types.ResponseTypeAnswer, Done: true, Content: "duplicate must not append", Usage: usage},
	}}
	manage := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{SessionID: "trailer"},
		PipelineContext: types.PipelineContext{EventBus: bus},
	}
	plugin := &PluginChatCompletionStream{modelService: &stubModelService{model: model}}
	require.Nil(t, plugin.OnEvent(t.Context(), types.CHAT_COMPLETION_STREAM, manage, func() *PluginError { return nil }))
	require.Eventually(t, func() bool {
		bus.mu.Lock()
		defer bus.mu.Unlock()
		for _, e := range bus.events {
			if d, ok := e.Data.(event.AgentFinalAnswerData); ok && d.Done {
				return true
			}
		}
		return false
	}, 2*time.Second, 5*time.Millisecond)
	bus.mu.Lock()
	defer bus.mu.Unlock()
	content := ""
	closed := 0
	for _, e := range bus.events {
		if d, ok := e.Data.(event.AgentFinalAnswerData); ok {
			content += d.Content
			if d.Done {
				closed++
				require.Equal(t, usage, d.Usage)
				require.True(t, d.Truncated)
			}
		}
	}
	require.Equal(t, "answer", content)
	require.Equal(t, 1, closed)
}
