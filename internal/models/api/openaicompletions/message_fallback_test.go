package openaicompletions

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A gateway that "fake streams" sends the whole answer in choice.message
// instead of choice.delta. Before the fallback the round looked empty and
// the agent answered nothing (Tencent/WeKnora#3570).
func TestChatStream_MessageFallbackWhenDeltaIsEmpty(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"index\":0,\"message\":{\"role\":\"assistant\"," +
				"\"content\":\"Hello from the gateway\"," +
				"\"tool_calls\":[" +
				"{\"id\":\"call-a\",\"type\":\"function\"," +
				"\"function\":{\"name\":\"search\",\"arguments\":\"{\\\"q\\\":\\\"a\\\"}\"}}," +
				"{\"id\":\"call-b\",\"type\":\"function\"," +
				"\"function\":{\"name\":\"lookup\",\"arguments\":\"{\\\"q\\\":\\\"b\\\"}\"}}" +
				"]},\"finish_reason\":\"tool_calls\"}]}\n\n" +
				"data: [DONE]\n\n"))
	}))
	defer server.Close()

	c := New(Config{
		Endpoint: api.Endpoint{BaseURL: server.URL, Model: "m"}, Settings: api.DefaultOpenAICompletions(),
	})
	ch, err := c.ChatStream(context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil)
	require.NoError(t, err)

	var answer strings.Builder
	var last types.StreamResponse
	for chunk := range ch {
		switch chunk.ResponseType {
		case types.ResponseTypeAnswer:
			answer.WriteString(chunk.Content)
			if chunk.Done {
				last = chunk
			}
		case types.ResponseTypeError:
			t.Fatalf("unexpected error: %s", chunk.Content)
		}
	}
	assert.Equal(t, "Hello from the gateway", answer.String())
	require.Len(t, last.ToolCalls, 2, "both parallel calls from the message must survive")
	assert.Equal(t, "search", last.ToolCalls[0].Function.Name)
	assert.Equal(t, `{"q":"a"}`, last.ToolCalls[0].Function.Arguments)
	assert.Equal(t, "lookup", last.ToolCalls[1].Function.Name)
	assert.Equal(t, `{"q":"b"}`, last.ToolCalls[1].Function.Arguments)
	assert.NotEqual(t, last.ToolCalls[0].ID, last.ToolCalls[1].ID)
	assert.Equal(t, "tool_calls", last.FinishReason)
}

// A chunk that mixes both keeps the delta's own values: the message is a
// fallback for empty fields, not an override.
func TestChatStream_DeltaWinsOverMessageWhenBothPresent(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"delta wins\"}," +
				"\"message\":{\"role\":\"assistant\",\"content\":\"message loses\"},\"finish_reason\":\"stop\"}]}\n\n" +
				"data: [DONE]\n\n"))
	}))
	defer server.Close()

	c := New(Config{
		Endpoint: api.Endpoint{BaseURL: server.URL, Model: "m"}, Settings: api.DefaultOpenAICompletions(),
	})
	ch, err := c.ChatStream(context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil)
	require.NoError(t, err)

	var answer strings.Builder
	for chunk := range ch {
		if chunk.ResponseType == types.ResponseTypeAnswer {
			answer.WriteString(chunk.Content)
		}
		if chunk.ResponseType == types.ResponseTypeError {
			t.Fatalf("unexpected error: %s", chunk.Content)
		}
	}
	assert.Equal(t, "delta wins", answer.String())
}

// A gateway that streams normally and then repeats the whole answer in the
// final chunk's message must not have it emitted twice: the fallback only
// fills fields no delta ever carried. Tool calls without an index would
// otherwise merge into the streamed call and corrupt its arguments.
func TestChatStream_FinalMessageDoesNotDuplicateStreamedDelta(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hello\",\"tool_calls\":[" +
				"{\"index\":0,\"id\":\"call-a\",\"type\":\"function\"," +
				"\"function\":{\"name\":\"search\",\"arguments\":\"{\\\"q\\\":\\\"a\\\"}\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"index\":0,\"delta\":{},\"message\":{\"role\":\"assistant\"," +
				"\"content\":\"Hello\",\"tool_calls\":[" +
				"{\"id\":\"call-a\",\"type\":\"function\"," +
				"\"function\":{\"name\":\"search\",\"arguments\":\"{\\\"q\\\":\\\"a\\\"}\"}}]}," +
				"\"finish_reason\":\"tool_calls\"}]}\n\n" +
				"data: [DONE]\n\n"))
	}))
	defer server.Close()

	c := New(Config{
		Endpoint: api.Endpoint{BaseURL: server.URL, Model: "m"}, Settings: api.DefaultOpenAICompletions(),
	})
	ch, err := c.ChatStream(context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil)
	require.NoError(t, err)

	var answer strings.Builder
	var last types.StreamResponse
	for chunk := range ch {
		switch chunk.ResponseType {
		case types.ResponseTypeAnswer:
			answer.WriteString(chunk.Content)
			if chunk.Done {
				last = chunk
			}
		case types.ResponseTypeError:
			t.Fatalf("unexpected error: %s", chunk.Content)
		}
	}
	assert.Equal(t, "Hello", answer.String(), "final message must not repeat streamed content")
	require.Len(t, last.ToolCalls, 1, "final message must not duplicate the streamed call")
	assert.Equal(t, `{"q":"a"}`, last.ToolCalls[0].Function.Arguments)
}
