package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/compaction"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/api/openaicompletions"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const overflowQueryMarker = "CURRENT_TASK_EXPORT_ONLY_APPROVED_ROWS"

type overflowWireRecorder struct {
	mu       sync.Mutex
	requests []string
	reject   func(http.ResponseWriter, int) bool
}

func (r *overflowWireRecorder) serve(w http.ResponseWriter, req *http.Request) {
	var body struct {
		Messages []struct{ Content string }
	}
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var parts []string
	for _, msg := range body.Messages {
		parts = append(parts, msg.Content)
	}
	text := strings.Join(parts, "\n")
	r.mu.Lock()
	r.requests = append(r.requests, text)
	attempt := len(r.requests)
	r.mu.Unlock()
	if r.reject != nil {
		if r.reject(w, attempt) {
			return
		}
	} else if attempt == 1 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"error":{"message":"maximum context length exceeded",`+
			`"type":"invalid_request_error","code":"context_length_exceeded"}}`)
		return
	}
	answer := "Short summary of the available conversation."
	if strings.Contains(text, overflowQueryMarker) {
		answer += " " + overflowQueryMarker
	}
	encoded, _ := json.Marshal(answer)
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%s},"+
		"\"finish_reason\":\"stop\"}]}\n\n", encoded)
}

func overflowMessages(withSummary bool) []chat.Message {
	messages := []chat.Message{{Role: "system", Content: "Follow the user's request."}}
	if withSummary {
		messages = append(messages, compaction.SummaryMessage("Earlier completed work."))
	}
	messages = append(messages, chat.Message{Role: "user", Content: overflowQueryMarker})
	for i := range 8 {
		id := fmt.Sprintf("overflow-call-%d", i)
		messages = append(messages,
			chat.Message{Role: "assistant", ToolCalls: []chat.ToolCall{{
				ID: id, Type: "function",
				Function: chat.FunctionCall{Name: "read_file", Arguments: `{"path":"/workspace/input.csv"}`},
			}}},
			chat.Message{
				Role: "tool", ToolCallID: id, Name: "read_file",
				Content: strings.Repeat("ordinary table row ", 450),
			},
		)
	}
	return messages
}

func TestOverflowRecoveryPreservesCurrentTask(t *testing.T) {
	for _, withSummary := range []bool{false, true} {
		t.Run(fmt.Sprintf("loaded_checkpoint_%v", withSummary), func(t *testing.T) {
			t.Setenv("SSRF_WHITELIST", "127.0.0.1")
			recorder := &overflowWireRecorder{}
			server := httptest.NewServer(http.HandlerFunc(recorder.serve))
			defer server.Close()
			model := openaicompletions.New(openaicompletions.Config{Endpoint: api.Endpoint{
				BaseURL: server.URL, Model: "overflow-test", Client: server.Client(),
			}})
			engine := newTestEngine(t, model, withMaxContextTokens(40000), withMaxCompletionTokens(4000))
			engine.compactor = compaction.New(model, engine.tokenEstimator, compaction.Settings{
				Enabled: true, MaxContextTokens: 40000, ReserveTokens: 8000, KeepRecentTokens: 2000,
			})
			messages := overflowMessages(withSummary)
			before := engine.tokenEstimator.EstimateMessages(messages)
			response, err := engine.callLLMWithRetry(t.Context(), &messages, nil,
				&types.AgentState{}, overflowQueryMarker, 0, "overflow-session")
			require.NoError(t, err)
			require.NotNil(t, response)
			recorder.mu.Lock()
			requests := append([]string(nil), recorder.requests...)
			recorder.mu.Unlock()
			require.GreaterOrEqual(t, len(requests), 3)
			require.True(t, strings.Contains(requests[0], overflowQueryMarker))
			seenBySummarizer := false
			for _, request := range requests[1 : len(requests)-1] {
				seenBySummarizer = seenBySummarizer || strings.Contains(request, overflowQueryMarker)
			}
			seenOnRetry := strings.Contains(requests[len(requests)-1], overflowQueryMarker)
			t.Logf("HTTP requests=%d; before=%d after=%d; current task in summary input=%v; in retry=%v",
				len(requests), before, engine.tokenEstimator.EstimateMessages(messages), seenBySummarizer, seenOnRetry)
			assert.True(t, seenBySummarizer, "overflow recovery must give the current request to the summarizer")
			assert.True(t, seenOnRetry, "successful retry must retain the current task")
		})
	}
}

func TestLlamaCppOverflowRecovery(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	const full = `{"error":{"code":500,"message":"Context size has been exceeded.","type":"server_error"}}`
	const tooLarge = `{"error":{"code":400,"type":"exceed_context_size_error"}}`
	for _, tc := range []struct {
		name   string
		status int
		body   string
		final  bool
		repeat bool
	}{
		{name: "round_http", status: http.StatusInternalServerError, body: full},
		{name: "round_http_repeated", status: http.StatusInternalServerError, body: full, repeat: true},
		{name: "round_sse", status: http.StatusOK, body: full},
		{name: "final_http", status: http.StatusInternalServerError, body: full, final: true},
		{name: "final_http_type_only", status: http.StatusBadRequest, body: tooLarge, final: true},
		{name: "final_sse", status: http.StatusOK, body: full, final: true},
		{name: "final_sse_type_only", status: http.StatusOK, body: tooLarge, final: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &overflowWireRecorder{reject: func(w http.ResponseWriter, attempt int) bool {
				// This single-turn history needs one summary between the two answer requests.
				if attempt != 1 && (!tc.repeat || attempt != 3) {
					return false
				}
				if tc.status != http.StatusOK {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					_, _ = fmt.Fprint(w, tc.body)
					return true
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Discard this draft."}}]}`+"\n\n")
				_, _ = fmt.Fprintf(w, "data: %s\n\n", tc.body)
				return true
			}}
			server := httptest.NewServer(http.HandlerFunc(recorder.serve))
			defer server.Close()
			model := openaicompletions.New(openaicompletions.Config{Endpoint: api.Endpoint{
				BaseURL: server.URL, Model: "overflow-test", Client: server.Client(),
			}})
			engine := newTestEngine(t, model, withMaxContextTokens(40000), withMaxCompletionTokens(4000))
			engine.compactor = compaction.New(model, engine.tokenEstimator, compaction.Settings{
				Enabled: true, MaxContextTokens: 40000, ReserveTokens: 8000, KeepRecentTokens: 2000,
			})
			events := &truncationRecorder{}
			events.attach(engine.eventBus)
			messages := overflowMessages(false)
			state := &types.AgentState{}
			var answer string
			var err error
			if tc.final {
				err = engine.streamFinalAnswerToEventBus(t.Context(), overflowQueryMarker, state, "session", messages)
				answer = state.FinalAnswer
			} else {
				var resp *types.ChatResponse
				resp, err = engine.callLLMWithRetry(t.Context(), &messages, nil,
					state, overflowQueryMarker, 1, "session")
				if resp != nil {
					answer = resp.Content
				}
			}
			recorder.mu.Lock()
			defer recorder.mu.Unlock()
			require.Equal(t, 3, len(recorder.requests), "rejected request, summary, one retry")
			require.Less(t, len(recorder.requests[2]), len(recorder.requests[0]))
			require.Contains(t, recorder.requests[2], overflowQueryMarker)
			require.NotContains(t, recorder.requests[2], "Discard this draft.")
			if tc.repeat {
				require.ErrorContains(t, err, "Context size has been exceeded.")
				return
			}
			require.NoError(t, err)
			require.Contains(t, answer, overflowQueryMarker)
			require.NotContains(t, answer, "Discard this draft.")
			if tc.status == http.StatusOK {
				var rendered string
				resets := 0
				for _, evt := range events.snapshot() {
					if evt.Replace {
						require.Equal(t, "Discard this draft.", rendered)
						rendered = ""
						resets++
					}
					rendered += evt.Content
				}
				require.Equal(t, 1, resets)
				require.Equal(t, answer, rendered)
			}
		})
	}
}

func TestOverflowRecoveryKeepsStructuredHistoryWithoutCompaction(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	recorder := &overflowWireRecorder{}
	server := httptest.NewServer(http.HandlerFunc(recorder.serve))
	defer server.Close()
	model := openaicompletions.New(openaicompletions.Config{Endpoint: api.Endpoint{
		BaseURL: server.URL, Model: "overflow-test", Client: server.Client(),
	}})
	engine := newTestEngine(t, model, withMaxContextTokens(40000))
	messages := overflowMessages(true)[:3]
	expected := append([]chat.Message(nil), messages...)
	response, err := engine.callLLMWithRetry(t.Context(), &messages, nil,
		&types.AgentState{}, overflowQueryMarker, 0, "overflow-session")
	require.NoError(t, err)
	require.NotNil(t, response)
	assert.Equal(t, expected, messages, "a no-op compaction must retain summary/user boundaries")
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	require.Len(t, recorder.requests, 2)
	assert.Contains(t, recorder.requests[1], overflowQueryMarker)
}
