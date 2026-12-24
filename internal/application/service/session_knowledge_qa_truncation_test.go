package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestConsumeFallbackStreamTruncation(t *testing.T) {
	tests := []struct {
		name      string
		chunks    []string
		reason    string
		truncated bool
	}{
		{"empty length", nil, "length", true},
		{"whitespace length", []string{" ", "\n"}, "length", true},
		{"partial length", []string{"first ", "second"}, "length", true},
		{"max tokens", nil, "max_tokens", true},
		{"max output tokens", nil, "max_output_tokens", true},
		{"normalized reason", nil, " LENGTH ", true},
		{"natural stop", []string{"first ", "second"}, "stop", false},
		{"empty stop", nil, "stop", false},
		{"unknown reason", []string{"answer"}, "unknown", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bus := event.NewEventBus()
			var answers []event.AgentFinalAnswerData
			bus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
				answers = append(answers, evt.Data.(event.AgentFinalAnswerData))
				return nil
			})
			cm := &types.ChatManage{}
			cm.EventBus = bus.AsEventBusInterface()
			ch := make(chan types.StreamResponse, len(tt.chunks)+3)
			ch <- types.StreamResponse{ResponseType: types.ResponseTypeThinking, Content: "reasoning", Done: true}
			for _, chunk := range tt.chunks {
				ch <- types.StreamResponse{
					ResponseType: types.ResponseTypeAnswer, Content: chunk, FinishReason: "length",
				}
			}
			ch <- types.StreamResponse{ResponseType: types.ResponseTypeAnswer, Done: true, FinishReason: tt.reason}
			ch <- types.StreamResponse{ResponseType: types.ResponseTypeAnswer, Done: true}
			close(ch)
			(&sessionService{}).consumeFallbackStream(context.Background(), cm, ch, modelcontext.NewRegistry(false))
			// Contract after the usage-trailer deferral: content events carry
			// the chunks and the closing tail; exactly one Done event closes
			// the stream last and alone carries the truncation flag.
			require.GreaterOrEqual(t, len(answers), 1, "ignore reasoning and duplicate EOF")
			var delivered strings.Builder
			for _, answer := range answers[:len(answers)-1] {
				delivered.WriteString(answer.Content)
				require.True(t, answer.IsFallback)
				require.False(t, answer.Done, "content events must not close the answer")
				require.False(t, answer.Truncated)
			}
			last := answers[len(answers)-1]
			require.True(t, last.Done, "the closing event carries Done")
			require.Equal(t, tt.truncated, last.Truncated)
			require.NotNil(t, cm.ChatResponse)
			require.Equal(t, delivered.String(), cm.ChatResponse.Content, "store all emitted chunks")
			original := strings.Join(tt.chunks, "")
			if tt.truncated && strings.TrimSpace(original) == "" {
				// The fallback text rides the tail event.
				require.NotEmpty(t, strings.TrimSpace(delivered.String()))
			} else {
				require.Equal(t, original, delivered.String(), "partial and natural-stop answers must be preserved")
			}
		})
	}
}

func TestConsumeFallbackStreamDecodedTerminalContent(t *testing.T) {
	const resource = "resource://AbCdEfGhIjKlMnOpQrStUv"
	for _, tc := range []struct {
		name   string
		chunks []string
		want   string
	}{
		{"terminal text", []string{"last text"}, "last text"},
		{"held suffix", []string{"answer", ""}, "answer"},
		{"split resource", []string{"res://00", "01", ""}, resource},
		{"dropped private handle", []string{"res://9999"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := modelcontext.NewRegistry(false)
			registry.EncodeMessages([]chat.Message{{Role: "user", Content: resource}})
			bus := event.NewEventBus()
			var answers []event.AgentFinalAnswerData
			bus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
				answers = append(answers, evt.Data.(event.AgentFinalAnswerData))
				return nil
			})
			cm := &types.ChatManage{}
			cm.EventBus = bus.AsEventBusInterface()
			ch := make(chan types.StreamResponse, len(tc.chunks))
			for i, chunk := range tc.chunks {
				ch <- types.StreamResponse{
					ResponseType: types.ResponseTypeAnswer, Content: chunk,
					Done: i == len(tc.chunks)-1, FinishReason: "length",
				}
			}
			close(ch)
			(&sessionService{}).consumeFallbackStream(context.Background(), cm, ch, registry)
			require.NotEmpty(t, answers)
			last := answers[len(answers)-1]
			require.True(t, last.Truncated)
			require.True(t, last.Done)
			if tc.want != "" {
				require.Equal(t, tc.want, cm.ChatResponse.Content)
			} else {
				require.NotEmpty(t, strings.TrimSpace(cm.ChatResponse.Content))
				require.NotContains(t, cm.ChatResponse.Content, "res://")
			}
		})
	}
}

func TestConsumeFallbackStreamPrematureClose(t *testing.T) {
	bus := event.NewEventBus()
	var answers []event.AgentFinalAnswerData
	bus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		answers = append(answers, evt.Data.(event.AgentFinalAnswerData))
		return nil
	})
	cm := &types.ChatManage{}
	cm.EventBus = bus.AsEventBusInterface()
	cm.FallbackResponse = "configured fallback"
	ch := make(chan types.StreamResponse, 1)
	ch <- types.StreamResponse{
		ResponseType: types.ResponseTypeAnswer, Content: "partial ", FinishReason: "length",
	}
	close(ch)
	(&sessionService{}).consumeFallbackStream(context.Background(), cm, ch, modelcontext.NewRegistry(false))
	require.Len(t, answers, 2)
	require.Equal(t, "partial ", answers[0].Content)
	require.False(t, answers[0].Done)
	require.Equal(t, event.AgentFinalAnswerData{
		Content: cm.FallbackResponse, Done: true, IsFallback: true,
	}, answers[1], "a missing Done marker must keep the existing fixed-fallback behavior")
}

func TestConsumeFallbackStreamStoppedDoesNotAddFixedResponse(t *testing.T) {
	bus := event.NewEventBus()
	var answers []event.AgentFinalAnswerData
	bus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		answers = append(answers, evt.Data.(event.AgentFinalAnswerData))
		return nil
	})
	cm := &types.ChatManage{}
	cm.EventBus = bus.AsEventBusInterface()
	cm.FallbackResponse = "configured fallback"
	ch := make(chan types.StreamResponse, 1)
	ch <- types.StreamResponse{ResponseType: types.ResponseTypeAnswer, Content: "partial "}
	close(ch)
	// The user pressed stop: the request context is cancelled and the provider
	// closes its channel without a Done marker.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	(&sessionService{}).consumeFallbackStream(ctx, cm, ch, modelcontext.NewRegistry(false))
	require.Len(t, answers, 1)
	require.Equal(t, "partial ", answers[0].Content)
}

// TestConsumeFallbackStreamStreamErrorDoesNotAddFixedResponse records that a
// provider error mid-stream is not a successful answer: the error must
// surface as an EventError (like the main chat completion stream does) and
// the configured fixed response must not be emitted as a Done answer, which
// would otherwise persist the failed turn as a successful one.
func TestConsumeFallbackStreamStreamErrorDoesNotAddFixedResponse(t *testing.T) {
	bus := event.NewEventBus()
	var answers []event.AgentFinalAnswerData
	bus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		answers = append(answers, evt.Data.(event.AgentFinalAnswerData))
		return nil
	})
	var streamErrors []event.ErrorData
	bus.On(event.EventError, func(_ context.Context, evt event.Event) error {
		streamErrors = append(streamErrors, evt.Data.(event.ErrorData))
		return nil
	})
	cm := &types.ChatManage{}
	cm.EventBus = bus.AsEventBusInterface()
	cm.FallbackResponse = "configured fallback"
	ch := make(chan types.StreamResponse, 2)
	ch <- types.StreamResponse{ResponseType: types.ResponseTypeAnswer, Content: "partial "}
	ch <- types.StreamResponse{ResponseType: types.ResponseTypeError, Content: "provider boom"}
	close(ch)
	(&sessionService{}).consumeFallbackStream(context.Background(), cm, ch, modelcontext.NewRegistry(false))
	require.Len(t, streamErrors, 1)
	require.Equal(t, "provider boom", streamErrors[0].Error)
	require.Len(t, answers, 1)
	require.Equal(t, "partial ", answers[0].Content)
	for _, answer := range answers {
		require.NotEqual(t, cm.FallbackResponse, answer.Content)
	}
}

// TestConsumeFallbackStreamStoppedErrorChunkIsNotFailure records that the
// error chunk a provider sends after the user presses stop (Ollama sends
// "context canceled") is not a failed answer: no EventError may be emitted
// and the partial answer stays as it is, with no fixed response appended.
func TestConsumeFallbackStreamStoppedErrorChunkIsNotFailure(t *testing.T) {
	bus := event.NewEventBus()
	var answers []event.AgentFinalAnswerData
	bus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		answers = append(answers, evt.Data.(event.AgentFinalAnswerData))
		return nil
	})
	var streamErrors []event.ErrorData
	bus.On(event.EventError, func(_ context.Context, evt event.Event) error {
		streamErrors = append(streamErrors, evt.Data.(event.ErrorData))
		return nil
	})
	cm := &types.ChatManage{}
	cm.EventBus = bus.AsEventBusInterface()
	cm.FallbackResponse = "configured fallback"
	ch := make(chan types.StreamResponse, 2)
	ch <- types.StreamResponse{ResponseType: types.ResponseTypeAnswer, Content: "partial "}
	ch <- types.StreamResponse{ResponseType: types.ResponseTypeError, Content: "context canceled"}
	close(ch)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	(&sessionService{}).consumeFallbackStream(ctx, cm, ch, modelcontext.NewRegistry(false))
	require.Empty(t, streamErrors, "a stop must not surface as a stream error")
	require.Len(t, answers, 1)
	require.Equal(t, "partial ", answers[0].Content)
}
