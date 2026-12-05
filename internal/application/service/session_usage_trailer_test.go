package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestFallbackKeepsUsageTrailerAfterFinish(t *testing.T) {
	bus := event.NewEventBus()
	var answers []event.AgentFinalAnswerData
	bus.On(event.EventAgentFinalAnswer, func(_ context.Context, e event.Event) error {
		answers = append(answers, e.Data.(event.AgentFinalAnswerData))
		return nil
	})
	usage := &types.TokenUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 20, CacheReadTokens: 7}
	manage := &types.ChatManage{}
	manage.EventBus = bus.AsEventBusInterface()
	ch := make(chan types.StreamResponse, 3)
	ch <- types.StreamResponse{
		ResponseType: types.ResponseTypeAnswer, Content: "answer", Done: true, FinishReason: "length",
	}
	ch <- types.StreamResponse{
		ResponseType: types.ResponseTypeAnswer, Content: "duplicate must not append", Done: true, Usage: usage,
	}
	close(ch)
	(&sessionService{}).consumeFallbackStream(t.Context(), manage, ch, modelcontext.NewRegistry(false))
	require.Len(t, answers, 2)
	require.Equal(t, "answer", answers[0].Content)
	require.False(t, answers[0].Done)
	require.True(t, answers[1].Done)
	require.True(t, answers[1].Truncated)
	require.Equal(t, usage, answers[1].Usage)
	require.Equal(t, "answer", manage.ChatResponse.Content)
	require.Equal(t, *usage, manage.ChatResponse.Usage)
}

func TestFallbackUsageDrainStopsOnCanceledFinishedTurn(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	bus := event.NewEventBus()
	var answers []event.AgentFinalAnswerData
	bus.On(event.EventAgentFinalAnswer, func(_ context.Context, e event.Event) error {
		d := e.Data.(event.AgentFinalAnswerData)
		answers = append(answers, d)
		if d.Content != "" {
			cancel()
		}
		return nil
	})
	manage := &types.ChatManage{}
	manage.EventBus = bus.AsEventBusInterface()
	ch := make(chan types.StreamResponse, 1)
	ch <- types.StreamResponse{ResponseType: types.ResponseTypeAnswer, Content: "answer", Done: true}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		(&sessionService{}).consumeFallbackStream(ctx, manage, ch, modelcontext.NewRegistry(false))
	}()
	select {
	case <-exited:
	case <-time.After(time.Second):
		close(ch)
		<-exited
		t.Fatal("usage drain ignored cancellation")
	}
	require.Len(t, answers, 2)
	require.True(t, answers[1].Done)
	require.Nil(t, answers[1].Usage)
	require.Equal(t, "answer", manage.ChatResponse.Content)
}
