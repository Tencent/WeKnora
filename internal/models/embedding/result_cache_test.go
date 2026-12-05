package embedding

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/panjf2000/ants/v2"
	"github.com/stretchr/testify/require"
)

func TestEmbeddingCacheReusesResultsAcrossClientsAndSeparatesPurpose(t *testing.T) {
	t.Setenv("WEKNORA_EMBEDDING_CACHE_BYTES", "524288")
	t.Setenv("BATCH_EMBED_SIZE", "2")
	upstream := newUpstream(t)
	pool, err := ants.NewPool(2)
	require.NoError(t, err)
	defer pool.Release()
	model := &types.Model{
		ID: t.Name(), TenantID: 1, Name: "embedding-model", Source: types.ModelSourceRemote,
		Parameters: types.ModelParameters{Provider: "generic", BaseURL: upstream.url + "/v1", APIKey: "fixture"},
	}
	build := func() Embedder {
		result, err := NewEmbedder(ConfigFromModel(model, "", ""), NewBatchEmbedder(pool), nil)
		require.NoError(t, err)
		return result
	}
	first := build()
	ctx := context.Background()
	got, err := first.BatchEmbedWithPool(ctx, first, []string{"a", "bb"})
	require.NoError(t, err)
	require.Equal(t, [][]float32{{1}, {2}}, got)
	got[0][0] = 999
	second := build()
	got, err = second.BatchEmbed(ctx, []string{"bb", "a", "ccc"})
	require.NoError(t, err)
	require.Equal(t, [][]float32{{2}, {1}, {3}}, got)
	require.Len(t, upstream.requests, 2, "second rebuilt client should fetch only the new input")
	require.Len(t, upstream.requests[1].body["input"], 1)
	_, err = second.Embed(types.WithEmbedQuery(ctx), "a")
	require.NoError(t, err)
	require.Len(t, upstream.requests, 3, "query embedding must not reuse document vector")
	model.TenantID = 2
	_, err = build().Embed(ctx, "a")
	require.NoError(t, err)
	require.Len(t, upstream.requests, 4, "another workspace requires its own entry")
	model.Parameters.CustomHeaders = map[string]string{"X-Model-Version": "v2"}
	_, err = build().Embed(ctx, "a")
	require.NoError(t, err)
	require.Len(t, upstream.requests, 5, "changed runtime configuration requires a fresh vector")
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = second.Embed(canceled, "a")
	require.ErrorIs(t, err, context.Canceled)
}

func TestVectorCacheBoundsCopiesAndExpiry(t *testing.T) {
	c := newVectorCache(520)
	now := time.Now()
	keys := []embeddingCacheKey{{text: [32]byte{1}}, {text: [32]byte{2}}, {text: [32]byte{3}}}
	for i := range keys {
		c.put(keys[i], []float32{float32(i)}, now)
	}
	require.LessOrEqual(t, c.used, c.limit)
	require.Len(t, c.entries, 2)
	_, ok := c.get(keys[0], now)
	require.False(t, ok)
	v, ok := c.get(keys[1], now)
	require.True(t, ok)
	v[0] = 99
	v, _ = c.get(keys[1], now)
	require.Equal(t, float32(1), v[0])
	_, ok = c.get(keys[1], now.Add(embeddingCacheTTL))
	require.False(t, ok)
}

func TestEmbeddingCacheDisabledByDefault(t *testing.T) {
	t.Setenv("WEKNORA_EMBEDDING_CACHE_BYTES", "")
	up := newUpstream(t)
	cfg := Config{
		Source: types.ModelSourceRemote, Provider: "generic", BaseURL: up.url + "/v1",
		ModelName: "m", ModelID: t.Name(), TenantID: 1,
	}
	e, err := NewEmbedder(cfg, nil, nil)
	require.NoError(t, err)
	for range 2 {
		_, err = e.Embed(context.Background(), "same")
		require.NoError(t, err)
	}
	require.Len(t, up.requests, 2)
}

func TestEmbeddingCacheDoesNotStoreProviderErrors(t *testing.T) {
	t.Setenv("WEKNORA_EMBEDDING_CACHE_BYTES", "524288")
	allowLoopback(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "fixture rejected request", http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprint(w, `{"data":[{"index":0,"embedding":[1]}]}`)
	}))
	defer server.Close()
	e, err := NewEmbedder(Config{
		TenantID: 1, ModelID: t.Name(), Source: types.ModelSourceRemote,
		Provider: "generic", ModelName: "m", BaseURL: server.URL + "/v1",
	}, nil, nil)
	require.NoError(t, err)
	_, err = e.Embed(context.Background(), "same")
	require.Error(t, err)
	for range 2 {
		_, err = e.Embed(context.Background(), "same")
		require.NoError(t, err)
	}
	require.Equal(t, int32(2), calls.Load(), "successful retry should be cached, the error should not")
}

func TestEmbeddingCacheKeepsImageCallsUncached(t *testing.T) {
	t.Setenv("WEKNORA_EMBEDDING_CACHE_BYTES", "524288")
	up := newUpstream(t)
	cfg := Config{
		Source: types.ModelSourceRemote, Provider: "jina", BaseURL: up.url + "/v1",
		ModelName: "jina-embeddings-v4", ModelID: t.Name(), TenantID: 1,
	}
	e, err := NewEmbedder(cfg, nil, nil)
	require.NoError(t, err)
	ie, ok := AsImageEmbedder(e)
	require.True(t, ok)
	require.Equal(t, 5_000_000, ie.ImageLimits().MaxBytes)
	for range 2 {
		vectors, err := ie.BatchEmbedImages(context.Background(), pngs(2))
		require.NoError(t, err)
		require.Equal(t, [][]float32{{1}, {2}}, vectors)
	}
	require.Len(t, up.requests, 4, "both single-image requests must reach the provider on each call")
	cfg.Provider, cfg.ModelName = "openai", "text-embedding-3-small"
	textOnly, err := NewEmbedder(cfg, nil, nil)
	require.NoError(t, err)
	_, ok = AsImageEmbedder(textOnly)
	require.False(t, ok)
}

type cacheCancelEmbedder struct {
	Embedder
	cancel context.CancelFunc
	calls  int
}

func (e *cacheCancelEmbedder) BatchEmbed(context.Context, []string) ([][]float32, error) {
	e.calls++
	e.cancel()
	return [][]float32{{1}}, nil
}

func TestEmbeddingCacheDoesNotStoreCanceledResponses(t *testing.T) {
	t.Setenv("WEKNORA_EMBEDDING_CACHE_BYTES", "524288")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	inner := &cacheCancelEmbedder{cancel: cancel}
	e := wrapEmbeddingResultCache(inner, Config{TenantID: 1, ModelID: t.Name()}, nil)
	_, err := e.Embed(ctx, "same")
	require.ErrorIs(t, err, context.Canceled)
	_, err = e.Embed(context.Background(), "same")
	require.NoError(t, err)
	require.Equal(t, 2, inner.calls, "the canceled response must be fetched again")
}
