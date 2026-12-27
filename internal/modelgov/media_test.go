package modelgov

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/asr"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/panjf2000/ants/v2"
	"github.com/stretchr/testify/require"
)

func TestMeteredEmbeddingPoolAndRerank(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	t.Setenv("BATCH_EMBED_SIZE", "1")
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if strings.Contains(r.URL.Path, "rerank") {
			_, _ = io.WriteString(w, `{"results":[{"index":0,"relevance_score":0.9}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[{"index":0,"embedding":[1,0]}],"usage":{"total_tokens":10}}`)
	}))
	t.Cleanup(server.Close)
	workers, err := ants.NewPool(2)
	require.NoError(t, err)
	t.Cleanup(workers.Release)
	raw, err := embedding.NewEmbedder(embedding.Config{
		ModelName: "text-embedding-3-small", ModelID: "first", Source: types.ModelSourceRemote,
		BaseURL: server.URL, Provider: "openai", APIKey: "fixture", Dimensions: 2,
	}, embedding.NewBatchEmbedder(workers), nil)
	require.NoError(t, err)
	s := testStore(t, false)
	ctx := testContext(t)
	_, err = s.Save(ctx, Policy{TenantID: 1, Budgets: []Budget{{"kind", "embedding", "day", "calls", 2, 80, true}}})
	require.NoError(t, err)
	e := s.Embedding(1, &types.Model{ID: "first"}, raw)
	vectors, err := e.BatchEmbedWithPool(ctx, e, []string{"你好", "world"})
	require.NoError(t, err)
	require.Len(t, vectors, 2)
	_, err = e.Embed(ctx, "third")
	require.ErrorIs(t, err, ErrBudget)

	rank, err := rerank.NewReranker(&rerank.RerankerConfig{
		BaseURL: server.URL, ModelName: "rerank-test", APIKey: "fixture",
	})
	require.NoError(t, err)
	rr := s.Rerank(1, &types.Model{ID: "second"}, rank)
	docs, err := rr.Rerank(ctx, "query", []string{"first document"})
	require.NoError(t, err)
	require.Len(t, docs, 1)
	require.Equal(t, int32(3), hits.Load())
	r, err := s.Usage(ctx, 1, Filter{Group: "kind"})
	require.NoError(t, err)
	require.Len(t, r.Groups, 2)
	require.Equal(t, "embedding", r.Groups[0].Key)
	require.Equal(t, int64(20), r.Groups[0].TotalTokens)
	require.Equal(t, int64(1), r.Groups[0].Blocked)
	require.Equal(t, int64(1), r.Groups[1].Estimated)
}

type retrySpeech struct{ asr.ASR }

func (retrySpeech) Transcribe(ctx context.Context, _ []byte, _ string) (*asr.TranscriptionResult, error) {
	if err := api.BeforeRetry(ctx, &api.TransportError{Op: "read", Err: io.ErrUnexpectedEOF}); err != nil {
		return nil, err
	}
	return &asr.TranscriptionResult{Duration: 3.25}, nil
}

type readImage struct{ vlm.VLM }

func (readImage) PredictWithOptions(
	ctx context.Context, _ [][]byte, _ string, _ *vlm.PredictOptions,
) (string, error) {
	api.LogUsage(ctx, "vision", &types.TokenUsage{PromptTokens: 51, CompletionTokens: 4})
	return "图中文字", nil
}

func TestAudioRetriesAndImageUsage(t *testing.T) {
	s := testStore(t, false)
	ctx := testContext(t)
	p, err := s.Save(ctx, Policy{TenantID: 1, Budgets: []Budget{{"kind", "asr", "day", "calls", 1, 100, true}}})
	require.NoError(t, err)
	client := s.Speech(1, &types.Model{ID: "first"}, retrySpeech{})
	_, err = client.Transcribe(ctx, nil, "private.wav")
	require.ErrorIs(t, err, ErrBudget)
	p.Budgets[0].Limit = 3
	_, err = s.Save(ctx, p)
	require.NoError(t, err)
	_, err = client.Transcribe(ctx, nil, "private.wav")
	require.NoError(t, err)
	_, err = s.Vision(1, &types.Model{ID: "second"}, readImage{}).Predict(ctx, nil, "read")
	require.NoError(t, err)
	r, err := s.Usage(ctx, 1, Filter{Group: "kind"})
	require.NoError(t, err)
	require.Len(t, r.Groups, 2)
	require.Equal(t, int64(3), r.Groups[0].Calls)
	require.Equal(t, int64(1), r.Groups[0].Blocked)
	require.Equal(t, int64(3250), r.Groups[0].AudioMS)
	require.Zero(t, r.Groups[0].TotalTokens)
	require.Equal(t, int64(55), r.Groups[1].TotalTokens)
}
