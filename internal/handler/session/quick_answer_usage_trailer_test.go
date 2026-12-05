package session

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestQuickAnswerCompletionReportsRetainedProviderUsage(t *testing.T) {
	for _, present := range []bool{false, true} {
		t.Run(map[bool]string{false: "absent", true: "present"}[present], func(t *testing.T) {
			messages := &imageCompletionMessages{}
			stream := &imageCompletionStream{}
			h := &Handler{messageService: messages, streamManager: stream}
			bus := event.NewEventBus()
			msg := &types.Message{ID: "m", SessionID: "s", Role: "assistant", Content: "answer"}
			if present {
				msg.Usage = &types.TokenUsage{
					PromptTokens: 10, CompletionTokens: 5, TotalTokens: 20, CacheReadTokens: 7,
				}
			}
			ctx := types.WithExecutionTenant(context.Background(), 1)
			handler := h.setupStreamHandler(ctx, "s", "m", "req", 1, time.Now(), msg, bus)
			h.completeQuickAnswerTurn(ctx, &sseStreamContext{
				eventBus: bus, streamHandler: handler, assistantMessage: msg,
			}, "", "")
			found := 0
			for _, e := range stream.events {
				if e.Type == types.ResponseTypeComplete {
					found++
					require.Equal(t, msg.Usage, e.Usage)
					if present {
						require.Equal(t, msg.Usage, e.Data["usage"])
					} else {
						_, ok := e.Data["usage"]
						require.False(t, ok)
					}
				}
			}
			require.Equal(t, 1, found)
			require.NotNil(t, messages.saved)
			require.Equal(t, msg.Usage, messages.saved.Usage)
		})
	}
}
