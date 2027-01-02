// Package chatpipeline tests budget error propagation across chat streaming.
package chatpipeline

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/modelgov"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestBudgetQuickAnswerStream(t *testing.T) {
	bus := &syncEventBus{}
	model := &openStreamChat{closeStream: true, chunks: []types.StreamResponse{{
		ResponseType: types.ResponseTypeError,
		StreamCause:  modelgov.ErrBudget,
		Content:      modelgov.ErrBudget.Error(),
		NoReplay:     true,
		Done:         true,
		FinishReason: types.FinishReasonIncomplete,
	}}}
	cm := &types.ChatManage{}
	cm.EventBus = bus
	plugin := &PluginChatCompletionStream{modelService: &stubModelService{model: model}}
	require.Nil(t, plugin.OnEvent(t.Context(), types.CHAT_COMPLETION_STREAM, cm, func() *PluginError { return nil }))

	var code string
	require.Eventually(t, func() bool {
		bus.mu.Lock()
		defer bus.mu.Unlock()
		for _, ev := range bus.events {
			if data, ok := ev.Data.(event.ErrorData); ok {
				code = data.ErrorCode
				return true
			}
		}
		return false
	}, 2*time.Second, 5*time.Millisecond)
	require.Equal(t, "MODEL_BUDGET_EXCEEDED", code)
}
