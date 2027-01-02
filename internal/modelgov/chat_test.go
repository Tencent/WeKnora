package modelgov

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/api/openaicompletions"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/limiter"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

func routed(
	ctx context.Context, t *testing.T, s *Service, primary chat.Chat, factory ChatFactory, budgets ...Budget,
) chat.Chat {
	t.Helper()
	_, err := s.Save(ctx, Policy{TenantID: 1, Budgets: budgets, Routes: []Route{
		{Primary: "first", Backups: []string{"second", "third"}, Threshold: 1, Cooldown: 30, Timeout: 1},
	}})
	require.NoError(t, err)
	return s.Chat(ctx, 1, s.repo.(modelRepo).rows[0], primary, factory)
}

func TestOrderedFailoverAndRecovery(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	ctx := testContext(t)
	s := testStore(t, false)
	now := time.Now()
	s.now = func() time.Time { return now }
	var recovered atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Model string }
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(400)
			return
		}
		if !recovered.Load() {
			switch req.Model {
			case "first":
				w.WriteHeader(429)
				return
			case "second":
				w.WriteHeader(503)
				return
			}
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],
"usage":{"prompt_tokens":4,"completion_tokens":2,"total_tokens":6}}`)
	}))
	t.Cleanup(server.Close)
	newClient := func(_ context.Context, m *types.Model) (chat.Chat, error) {
		return openaicompletions.New(openaicompletions.Config{Endpoint: api.Endpoint{
			Model: m.ID, ModelID: m.ID, BaseURL: server.URL, Client: server.Client(),
		}, Settings: api.DefaultOpenAICompletions()}), nil
	}
	first, _ := newClient(ctx, s.repo.(modelRepo).rows[0])
	client := routed(ctx, t, s, first, newClient)
	send := func() Report {
		resp, err := client.Chat(ctx, []chat.Message{{Role: "user", Content: "你好"}}, nil)
		require.NoError(t, err)
		require.Equal(t, "ok", resp.Content)
		report, err := s.Usage(ctx, 1, Filter{})
		require.NoError(t, err)
		return report
	}
	r := send()
	require.Len(t, r.Recent, 3)
	require.Len(t, r.Circuits, 2)
	require.Equal(t, "third", r.Recent[0].ModelID)
	require.Equal(t, "first", r.Recent[0].PrimaryID)
	require.Equal(t, r.Recent[2].CallID, r.Recent[0].CallID)
	require.Equal(t, "server", r.Recent[0].TriggerReason)
	require.Equal(t, "rate_limit", r.Recent[1].TriggerReason)
	require.Equal(t, int64(6), r.Recent[0].TotalTokens)
	require.Equal(t, "reported", r.Recent[0].Quality)
	recovered.Store(true)
	now = now.Add(time.Second)
	r = send()
	require.Equal(t, "third", r.Recent[0].ModelID)
	require.Equal(t, int64(2), r.Daily[0].Blocked)
	now = now.Add(time.Minute)
	r = send()
	require.Equal(t, "first", r.Recent[0].ModelID)
	require.Equal(t, "success", r.Recent[0].Status)
	require.Empty(t, r.Circuits)
}

type fakeChat struct {
	embeddedChat
	err    error
	frames []types.StreamResponse
	stall  bool
}

func (f fakeChat) Chat(context.Context, []chat.Message, *chat.ChatOptions) (*types.ChatResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &types.ChatResponse{Content: "answer"}, nil
}

func (f fakeChat) ChatStream(
	_ context.Context, _ []chat.Message, _ *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	if f.stall {
		return make(chan types.StreamResponse), nil
	}
	ch := make(chan types.StreamResponse, len(f.frames))
	for _, frame := range f.frames {
		ch <- frame
	}
	close(ch)
	return ch, f.err
}

func TestDoNotReplay(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		reason string
	}{
		{"credentials", &api.HTTPError{StatusCode: 401}, "http"},
		{"cancelled", context.Canceled, "cancelled"},
		{"shared", &api.HTTPError{StatusCode: 429}, "rate_limit"},
		{"signed", &api.HTTPError{StatusCode: 503}, "server"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testContext(t)
			s := testStore(t, false)
			lookup := ctx
			if tc.name == "shared" {
				lookup = types.WithCaller(ctx, types.Caller{TenantID: 2})
			}
			client := routed(lookup, t, s, fakeChat{err: tc.err}, nil)
			msg := chat.Message{Role: "user", Content: "你好"}
			if tc.name == "signed" {
				msg.ReasoningSignature = "sig"
			}
			_, err := client.Chat(ctx, []chat.Message{msg}, nil)
			require.ErrorIs(t, err, tc.err)
			r, err := s.Usage(ctx, 1, Filter{})
			require.NoError(t, err)
			require.Len(t, r.Recent, 1)
			require.Equal(t, tc.reason, r.Recent[0].Reason)
			if tc.name == "shared" {
				require.Equal(t, "shared", r.Recent[0].Source)
				require.Empty(t, r.Recent[0].SessionID)
				require.Empty(t, r.Recent[0].Principal)
				require.Empty(t, r.Circuits)
			}
		})
	}
}

func TestEmptyResponseAndHTTP200GatewayFailover(t *testing.T) {
	for _, tc := range []struct {
		name         string
		body         string
		wantFailover bool
		wantReason   string
	}{
		{"empty choices", `{"id":"req-1","choices":[]}`, true, "empty_response"},
		{"gateway 429", `{"code":429,"msg":"调用频率（qpm）超限"}`, true, "rate_limit"},
		{"gateway 503", `{"error":{"code":503,"msg":"服务繁忙"}}`, true, "server"},
		{"gateway overloaded", `{"error":"upstream overloaded"}`, true, "server"},
		{"gateway 401", `{"code":401,"msg":"invalid api key"}`, false, "http"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testContext(t)
			s := testStore(t, false)
			primary := protocolChat(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.body)
			})
			client := routed(ctx, t, s, primary, func(context.Context, *types.Model) (chat.Chat, error) {
				return fakeChat{}, nil
			})
			resp, err := client.Chat(ctx, []chat.Message{{Role: "user", Content: "hi"}}, nil)
			r, usageErr := s.Usage(ctx, 1, Filter{})
			require.NoError(t, usageErr)
			if tc.wantFailover {
				require.NoError(t, err)
				require.Equal(t, "answer", resp.Content)
				require.Len(t, r.Recent, 2)
				require.Equal(t, tc.wantReason, r.Recent[0].TriggerReason)
				return
			}
			require.Error(t, err)
			require.Len(t, r.Recent, 1)
			require.Equal(t, tc.wantReason, r.Recent[0].Reason)
		})
	}

	t.Run("SSE top-level gateway 503 fails over via StreamCause", func(t *testing.T) {
		ctx := testContext(t)
		s := testStore(t, false)
		primary := protocolChat(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"code\":503,\"msg\":\"服务繁忙\"}\n\n")
		})
		end := types.StreamResponse{Done: true, FinishReason: "stop", Usage: &types.TokenUsage{TotalTokens: 3}}
		client := routed(ctx, t, s, primary, func(context.Context, *types.Model) (chat.Chat, error) {
			return fakeChat{frames: []types.StreamResponse{{Content: "backup"}, end}}, nil
		})
		stream, err := client.ChatStream(ctx, []chat.Message{{Role: "user", Content: "hi"}}, nil)
		require.NoError(t, err)
		var out string
		for frame := range stream {
			out += frame.Content
		}
		require.Equal(t, "backup", out)
		r, err := s.Usage(ctx, 1, Filter{})
		require.NoError(t, err)
		require.Len(t, r.Recent, 2)
		require.Equal(t, "server", r.Recent[0].TriggerReason)
	})

	t.Run("SSE zero-choice DONE stream fails over as empty_response", func(t *testing.T) {
		ctx := testContext(t)
		s := testStore(t, false)
		primary := protocolChat(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"id\":\"req-empty\",\"choices\":[]}\n\ndata: [DONE]\n\n")
		})
		end := types.StreamResponse{Done: true, FinishReason: "stop", Usage: &types.TokenUsage{TotalTokens: 3}}
		client := routed(ctx, t, s, primary, func(context.Context, *types.Model) (chat.Chat, error) {
			return fakeChat{frames: []types.StreamResponse{{Content: "backup"}, end}}, nil
		})
		stream, err := client.ChatStream(ctx, []chat.Message{{Role: "user", Content: "hi"}}, nil)
		require.NoError(t, err)
		var out string
		for frame := range stream {
			out += frame.Content
		}
		require.Equal(t, "backup", out)
		r, err := s.Usage(ctx, 1, Filter{})
		require.NoError(t, err)
		require.Len(t, r.Recent, 2)
		require.Equal(t, "empty_response", r.Recent[0].TriggerReason)
	})
}

func TestStreamBoundary(t *testing.T) {
	end := types.StreamResponse{Done: true, Usage: &types.TokenUsage{TotalTokens: 3}}
	usageFrame := types.StreamResponse{Done: true, Usage: &types.TokenUsage{TotalTokens: 8}}
	for _, tc := range []struct {
		name   string
		first  fakeChat
		want   string
		reason string
		count  int
	}{
		{"closed", fakeChat{}, "backup", "early_eof", 2},
		{"timeout", fakeChat{stall: true}, "backup", "timeout", 2},
		{"cut", fakeChat{frames: []types.StreamResponse{{Content: "partial"}}}, "partial", "early_eof", 1},
		{"error", fakeChat{frames: []types.StreamResponse{{
			ResponseType: types.ResponseTypeError, Content: "refusal", Done: true,
		}}}, "refusal", "error", 1},
		{"complete", fakeChat{frames: []types.StreamResponse{{Content: "primary"}, end, usageFrame}}, "primary", "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t, false)
			ctx := testContext(t)
			client := routed(ctx, t, s, tc.first, func(context.Context, *types.Model) (chat.Chat, error) {
				return fakeChat{frames: []types.StreamResponse{{Content: "backup"}, end, usageFrame}}, nil
			})
			stream, err := client.ChatStream(ctx, nil, nil)
			require.NoError(t, err)
			var answer string
			var last types.StreamResponse
			for frame := range stream {
				if frame.ResponseType != types.ResponseTypeError || tc.name == "error" {
					answer += frame.Content
				}
				last = frame
			}
			require.Equal(t, tc.want, answer)
			require.True(t, last.Done)
			if tc.name == "cut" {
				require.Equal(t, types.FinishReasonIncomplete, last.FinishReason)
				require.Equal(t, types.ResponseTypeError, last.ResponseType)
				require.True(t, last.NoReplay)
			}
			r, err := s.Usage(ctx, 1, Filter{})
			require.NoError(t, err)
			require.Len(t, r.Recent, tc.count)
			require.Equal(t, tc.reason, r.Recent[tc.count-1].Reason)
			if tc.count == 2 || tc.name == "complete" {
				require.Equal(t, int64(8), r.Recent[0].TotalTokens)
			}
		})
	}
}

func TestStreamCancellationAndBackupBudget(t *testing.T) {
	s := testStore(t, false)
	ctx := testContext(t)
	client := routed(ctx, t, s, fakeChat{stall: true, err: &api.HTTPError{StatusCode: 429}},
		func(context.Context, *types.Model) (chat.Chat, error) { return fakeChat{}, nil },
		Budget{Scope: "tenant", Period: "day", Metric: "calls", Limit: 2, WarnPercent: 90, Block: true})
	sub, cancel := context.WithCancel(ctx)
	stream, err := client.ChatStream(sub, nil, nil)
	require.NoError(t, err)
	cancel()
	_, ok := <-stream
	require.False(t, ok)
	_, err = client.Chat(ctx, nil, nil)
	require.ErrorIs(t, err, ErrBudget)
	r, err := s.Usage(ctx, 1, Filter{})
	require.NoError(t, err)
	require.Len(t, r.Recent, 3)
	require.Equal(t, int64(2), r.Balances[0].Used)
	require.Equal(t, int64(1), r.Daily[0].Blocked)
	require.Equal(t, int64(2), r.Daily[0].Failed)
}

func protocolChat(t *testing.T, handler http.HandlerFunc) chat.Chat {
	t.Helper()
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return openaicompletions.New(openaicompletions.Config{
		Endpoint: api.Endpoint{Model: "first", ModelID: "first", BaseURL: server.URL, Client: server.Client()},
		Settings: api.DefaultOpenAICompletions(),
	})
}

func TestTruncatedHTTPStream(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(map[bool]string{false: "before output", true: "after output"}[partial], func(t *testing.T) {
			raw := protocolChat(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.Header().Set("Content-Length", "2048")
				w.WriteHeader(http.StatusOK)
				if partial {
					_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"visible"}}]}`+"\n\n")
				}
				w.(http.Flusher).Flush()
			})
			s := testStore(t, false)
			ctx := testContext(t)
			client := routed(ctx, t, s, raw, func(context.Context, *types.Model) (chat.Chat, error) {
				return fakeChat{frames: []types.StreamResponse{{Content: "backup", Done: true}}}, nil
			})
			ch, err := client.ChatStream(ctx, []chat.Message{{Role: "user", Content: "query"}}, nil)
			require.NoError(t, err)
			var events []types.StreamResponse
			for e := range ch {
				events = append(events, e)
			}
			r, err := s.Usage(ctx, 1, Filter{})
			require.NoError(t, err)
			require.Len(t, r.Circuits, 1)
			if partial {
				require.Len(t, r.Recent, 1)
				require.Len(t, events, 2)
				require.Equal(t, "visible", events[0].Content)
				require.Equal(t, types.ResponseTypeError, events[1].ResponseType)
				require.True(t, events[1].NoReplay)
				return
			}
			require.Len(t, events, 1)
			require.Equal(t, "backup", events[0].Content)
			require.Len(t, r.Recent, 2)
			require.Equal(t, "early_eof", r.Recent[0].TriggerReason)
		})
	}
}

func TestImageRetryAdmission(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		s := testStore(t, false)
		ctx := testContext(t)
		var sent atomic.Int32
		raw := protocolChat(t, func(w http.ResponseWriter, _ *http.Request) {
			sent.Add(1)
			http.Error(w, "unsupported image input", http.StatusBadRequest)
		})
		client := routed(ctx, t, s, raw, nil, Budget{
			Scope: "tenant", Period: "day", Metric: "calls", Limit: 1, WarnPercent: 100, Block: true,
		})
		msgs := []chat.Message{{Role: "user", Content: "image", Images: []string{"https://example.org/image.png"}}}
		var err error
		if streaming {
			_, err = client.ChatStream(ctx, msgs, nil)
		} else {
			_, err = client.Chat(ctx, msgs, nil)
		}
		require.ErrorIs(t, err, ErrBudget)
		require.Equal(t, int32(1), sent.Load())
		r, err := s.Usage(ctx, 1, Filter{})
		require.NoError(t, err)
		require.Len(t, r.Recent, 2)
		require.Equal(t, r.Recent[0].CallID, r.Recent[1].CallID)
		require.Equal(t, "budget", r.Recent[0].Reason)
		require.Equal(t, "http", r.Recent[1].Reason)
	}
}

func TestQueueCancellationDoesNotStartAnAttempt(t *testing.T) {
	ctx := types.WithBackgroundTask(testContext(t))
	s := testStore(t, false)
	slots := limiter.NewLocalLimiter()
	limiter.SetGovernor(slots, 1)
	t.Cleanup(func() { limiter.SetGovernor(nil, 0) })
	release, err := slots.Acquire(ctx, "first", 1)
	require.NoError(t, err)
	defer release()
	raw, err := chat.NewChat(&chat.ChatConfig{
		Source: types.ModelSourceLocal, ModelName: "m", ModelID: "first",
	}, nil)
	require.NoError(t, err)
	client := routed(ctx, t, s, raw, nil)
	sub, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	_, err = client.ChatStream(sub, nil, nil)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	r, err := s.Usage(ctx, 1, Filter{})
	require.NoError(t, err)
	require.Empty(t, r.Circuits)
	require.Empty(t, r.Recent)
}

func TestBackupCapacityAndToolSnapshot(t *testing.T) {
	ctx := testContext(t)
	s := testStore(t, false)
	second := s.repo.(modelRepo).rows[1]
	second.Source = types.ModelSourceLocal
	second.Parameters.ContextWindow = 128
	second.Parameters.MaxOutputTokens = 16
	tools := []types.LLMToolCall{{ID: "id", Function: types.FunctionCall{Name: "look", Arguments: "{}"}}}
	frame := types.StreamResponse{ToolCalls: tools, Done: true, ResponseType: types.ResponseTypeAnswer}
	client := routed(ctx, t, s, fakeChat{err: &api.HTTPError{StatusCode: 429}},
		func(_ context.Context, m *types.Model) (chat.Chat, error) {
			require.Equal(t, "third", m.ID)
			return fakeChat{frames: []types.StreamResponse{frame, frame}}, nil
		})
	stream, err := client.ChatStream(ctx, nil, &chat.ChatOptions{MaxTokens: 32})
	require.NoError(t, err)
	for chunk := range stream {
		require.Equal(t, tools, chunk.ToolCalls)
	}
	r, err := s.Usage(ctx, 1, Filter{})
	require.NoError(t, err)
	require.Len(t, r.Recent, 2)
	require.Equal(t, "third", r.Recent[0].ModelID)
	require.Equal(t, "estimated", r.Recent[0].Quality)
	require.Equal(t, int64(toolTokens(tools)), r.Recent[0].OutputTokens)
}

func TestSharedKBStillHonorsOwnerLimit(t *testing.T) {
	s := testStore(t, false)
	ctx := types.WithCaller(testContext(t), types.Caller{TenantID: 2})
	ctx = types.WithModelActivity(ctx, types.ModelActivity{KBID: "kb", KBOwner: 1, AgentID: "other"})
	_, err := s.Save(ctx, Policy{TenantID: 1, Budgets: []Budget{{"kb", "kb", "day", "calls", 1, 100, true}}})
	require.NoError(t, err)
	c := s.Chat(ctx, 1, s.repo.(modelRepo).rows[0], fakeChat{}, nil)
	_, err = c.Chat(ctx, nil, nil)
	require.NoError(t, err)
	_, err = c.Chat(ctx, nil, nil)
	require.ErrorIs(t, err, ErrBudget)
	r, err := s.Usage(ctx, 1, Filter{})
	require.NoError(t, err)
	require.Equal(t, int64(1), r.Balances[0].Used)
	for _, e := range r.Recent {
		require.Equal(t, "kb", e.KBID)
		require.Empty(t, e.AgentID)
		require.Empty(t, e.Principal)
		require.Empty(t, e.APIKeyID)
	}
}
