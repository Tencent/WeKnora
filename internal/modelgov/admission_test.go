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
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

func TestFlatEmbeddingMessagesAdmitEachPost(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	for _, kind := range []string{"text", "image"} {
		t.Run(kind, func(t *testing.T) {
			var sent atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				sent.Add(1)
				_, _ = io.WriteString(w, `{"data":[{"index":0,"embedding":[1,0]}],"usage":{"total_tokens":10}}`)
			}))
			t.Cleanup(server.Close)
			raw, err := embedding.NewEmbedder(embedding.Config{
				ModelName: "Qwen/Qwen3-VL-Embedding-8B", ModelID: "first", Source: types.ModelSourceRemote,
				BaseURL: server.URL + "/v1", Provider: "generic", APIKey: "fixture", Dimensions: 2,
				Spec: &types.ModelSpecOverride{Compat: map[string]any{"batch_messages": false}},
			}, nil, nil)
			require.NoError(t, err)
			s := testStore(t, false)
			ctx := testContext(t)
			_, err = s.Save(ctx, Policy{
				TenantID: 1,
				Budgets:  []Budget{{"kind", "embedding", "day", "calls", 1, 80, true}},
				Prices:   map[string]Price{"first": {Currency: "USD", PerCall: .01}},
			})
			require.NoError(t, err)
			e := s.Embedding(1, &types.Model{ID: "first"}, raw)
			if kind == "text" {
				_, err = e.BatchEmbed(ctx, []string{"甲", "乙", "丙"})
			} else {
				images, ok := embedding.AsImageEmbedder(e)
				require.True(t, ok)
				img := embedding.Image{Data: []byte{0x89}, MIMEType: "image/png"}
				_, err = images.BatchEmbedImages(ctx, []embedding.Image{img, img, img})
			}
			require.ErrorIs(t, err, ErrBudget)
			require.Equal(t, int32(1), sent.Load())
			r, err := s.Usage(ctx, 1, Filter{})
			require.NoError(t, err)
			require.Len(t, r.Daily, 1)
			require.Equal(t, int64(1), r.Daily[0].Calls)
			require.Equal(t, int64(1), r.Daily[0].Blocked)
			require.Equal(t, int64(10), r.Daily[0].TotalTokens)
			require.Equal(t, int64(10000), r.Daily[0].CostMicros)
		})
	}
}

func TestThinkingReservationAndBackupCapacity(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sent.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(server.Close)
	raw, err := chat.NewChat(&chat.ChatConfig{
		ModelName: "claude-sonnet-4-5", ModelID: "first", Source: types.ModelSourceRemote,
		Provider: "anthropic", BaseURL: server.URL + "/v1", APIKey: "fixture",
	}, nil)
	require.NoError(t, err)
	opts := &chat.ChatOptions{MaxTokens: 2000, ReasoningEffort: api.ReasoningHigh}
	require.Equal(t, 18384, chat.OutputLimit(raw, opts))
	ctx := testContext(t)
	s := testStore(t, false)
	_, err = s.Save(ctx, Policy{TenantID: 1, Budgets: []Budget{{"tenant", "", "day", "tokens", 3000, 80, true}}})
	require.NoError(t, err)
	client := s.Chat(ctx, 1, s.repo.(modelRepo).rows[0], raw, nil)
	_, err = client.Chat(ctx, nil, opts)
	require.ErrorIs(t, err, ErrBudget)
	_, err = client.ChatStream(ctx, nil, opts)
	require.ErrorIs(t, err, ErrBudget)

	t.Setenv("VLM_MAX_TOKENS", "2000")
	vision, err := vlm.NewVLM(&vlm.Config{
		Provider: "anthropic", ModelName: "claude-sonnet-4-5", ModelID: "first",
		Source: types.ModelSourceRemote, BaseURL: server.URL + "/v1", APIKey: "fixture",
	}, nil)
	require.NoError(t, err)
	thinking := true
	_, err = s.Vision(1, s.repo.(modelRepo).rows[0], vision).PredictWithOptions(
		ctx, nil, "ocr", &vlm.PredictOptions{Thinking: &thinking})
	require.ErrorIs(t, err, ErrBudget)

	s = testStore(t, false)
	s.repo.(modelRepo).rows[1].Parameters.MaxOutputTokens = 3000
	client = routed(ctx, t, s, fakeChat{err: &api.HTTPError{StatusCode: 503}},
		func(_ context.Context, m *types.Model) (chat.Chat, error) {
			if m.ID == "second" {
				return raw, nil
			}
			return fakeChat{}, nil
		})
	resp, err := client.Chat(ctx, nil, opts)
	require.NoError(t, err)
	require.Equal(t, "answer", resp.Content)
	require.Zero(t, sent.Load())
	r, err := s.Usage(ctx, 1, Filter{})
	require.NoError(t, err)
	require.Len(t, r.Recent, 2)
	require.Equal(t, "third", r.Recent[0].ModelID)
}

func TestEvaluationIsMeteredButNeverRerouted(t *testing.T) {
	ctx := context.WithValue(testContext(t), types.PrivateEvaluationContextKey, true)
	s := testStore(t, false)
	upstream := &api.HTTPError{StatusCode: 503}
	client := routed(ctx, t, s, fakeChat{err: upstream}, nil,
		Budget{"tenant", "", "day", "calls", 2, 80, true})
	_, err := client.ChatStream(ctx, nil, nil)
	require.ErrorIs(t, err, upstream)
	_, err = client.Chat(ctx, nil, nil)
	require.ErrorIs(t, err, upstream)
	_, err = client.Chat(ctx, nil, nil)
	require.ErrorIs(t, err, ErrBudget)
	r, err := s.Usage(ctx, 1, Filter{})
	require.NoError(t, err)
	require.Empty(t, r.Circuits)
	require.Equal(t, int64(2), r.Balances[0].Used)
	require.Equal(t, int64(1), r.Daily[0].Blocked)
	require.Zero(t, r.Daily[0].Fallbacks)
}

func TestSignedToolContinuationStaysWithIssuer(t *testing.T) {
	ctx := testContext(t)
	s := testStore(t, false)
	now := time.Now()
	s.now = func() time.Time { return now }
	meta := types.ToolCallMetadata{"google": json.RawMessage(`{"thought_signature":"opaque"}`)}
	call := types.LLMToolCall{ID: "call", ProviderMetadata: meta}
	backup := func(_ context.Context, m *types.Model) (chat.Chat, error) {
		require.Equal(t, "second", m.ID)
		return fakeChat{frames: []types.StreamResponse{{ToolCalls: []types.LLMToolCall{call}, Done: true}}}, nil
	}
	client := routed(ctx, t, s, fakeChat{err: &api.HTTPError{StatusCode: 503}}, backup,
		Budget{"model", "second", "day", "calls", 3, 80, true})
	stream, err := client.ChatStream(ctx, nil, nil)
	require.NoError(t, err)
	frame, ok := <-stream
	require.True(t, ok)
	_, ok = <-stream
	require.False(t, ok)
	require.Len(t, frame.ToolCalls, 1)
	require.NotEmpty(t, frame.ReplayModelKey)
	msgs := []chat.Message{
		{
			Role: "assistant", ReplayModelKey: frame.ReplayModelKey,
			ToolCalls: []chat.ToolCall{{ID: "call", ProviderMetadata: frame.ToolCalls[0].ProviderMetadata}},
		},
		{Role: "tool", ToolCallID: "call", Content: "result"},
	}
	for _, restricted := range []context.Context{
		types.WithCaller(ctx, types.Caller{TenantID: 2}),
		context.WithValue(ctx, types.PrivateEvaluationContextKey, true),
		types.WithModelActivity(ctx, types.ModelActivity{Source: "debug"}),
	} {
		locked := s.Chat(restricted, 1, s.repo.(modelRepo).rows[0], fakeChat{}, nil)
		_, err = locked.Chat(ctx, msgs, nil)
		require.ErrorIs(t, err, ErrConflict)
		_, err = client.Chat(restricted, msgs, nil)
		require.ErrorIs(t, err, ErrConflict)
	}
	issuer := s.repo.(modelRepo).rows[1]
	issuer.Parameters.BaseURL = "https://changed.example"
	_, err = client.Chat(ctx, msgs, nil)
	require.ErrorIs(t, err, ErrConflict)
	issuer.Parameters.BaseURL = ""
	// Recreate the client. Neither a cooling primary nor a recovered one
	// can accept the backup's signed state.
	client = s.Chat(ctx, 1, s.repo.(modelRepo).rows[0], fakeChat{err: io.ErrUnexpectedEOF}, backup)
	for range 2 {
		_, err = client.Chat(ctx, msgs, nil)
		require.NoError(t, err)
		now = now.Add(time.Minute)
	}
	_, err = client.Chat(ctx, msgs, nil)
	require.ErrorIs(t, err, ErrBudget)
	r, err := s.Usage(ctx, 1, Filter{})
	require.NoError(t, err)
	require.Len(t, r.Recent, 5)
	continuations := 0
	for _, e := range r.Recent {
		require.Equal(t, "first", e.PrimaryID)
		if e.TriggerReason == "continuation" {
			continuations++
			require.Equal(t, "second", e.ModelID)
			require.Equal(t, 1, e.Attempt)
			require.Equal(t, e.ID, e.CallID)
		}
	}
	require.Equal(t, 3, continuations)
	_, err = client.Chat(ctx, append(msgs, chat.Message{Role: "assistant", ReasoningSignature: "primary"}), nil)
	require.ErrorIs(t, err, ErrConflict)
	_, err = s.Save(ctx, Policy{TenantID: 1, Revision: 1})
	require.NoError(t, err)
	_, err = client.ChatStream(ctx, msgs, nil)
	require.ErrorIs(t, err, ErrConflict)
}
