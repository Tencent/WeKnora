package embedding

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/utils/ollama"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/panjf2000/ants/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type ollamaEmbedRequest struct {
	Inputs  []string
	Options map[string]any
}

type ollamaEmbedStub struct {
	mu         sync.Mutex
	requests   []ollamaEmbedRequest
	embedCalls int
}

func newOllamaEmbedStub(t *testing.T) (*ollamaEmbedStub, string) {
	t.Helper()
	stub := &ollamaEmbedStub{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/":
			w.WriteHeader(http.StatusOK)
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"bge-m3:latest"}]}`))
		case "/api/embed":
			var body struct {
				Input   []string       `json:"input"`
				Options map[string]any `json:"options"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			stub.mu.Lock()
			stub.embedCalls++
			stub.requests = append(stub.requests, ollamaEmbedRequest{
				Inputs:  append([]string(nil), body.Input...),
				Options: body.Options,
			})
			stub.mu.Unlock()
			vectors := make([]string, 0, len(body.Input))
			for _, input := range body.Input {
				runes := []rune(input)
				first := 0
				if len(runes) > 0 {
					first = int(runes[0])
				}
				vectors = append(vectors, fmt.Sprintf("[%d,%d]", len(runes), first))
			}
			_, _ = fmt.Fprintf(w, `{"model":"bge-m3:latest","embeddings":[%s]}`, strings.Join(vectors, ","))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return stub, server.URL
}

func ollamaTestService(t *testing.T, url string) *ollama.OllamaService {
	t.Helper()
	t.Setenv("OLLAMA_BASE_URL", url)
	t.Setenv("OLLAMA_OPTIONAL", "")
	svc, err := ollama.GetOllamaService()
	require.NoError(t, err)
	return svc
}

func TestOllamaEmbeddingSplitsByTokenBudgetAndPreservesOrder(t *testing.T) {
	stub, url := newOllamaEmbedStub(t)
	embedder, err := newEmbedder(Config{
		Source:      types.ModelSourceLocal,
		ModelName:   "bge-m3:latest",
		Dimensions:  2,
		ExtraConfig: map[string]string{"max_batch_tokens": "170"},
	}, nil, ollamaTestService(t, url))
	require.NoError(t, err)

	texts := []string{
		strings.Repeat("a", 80),
		strings.Repeat("b", 81),
		strings.Repeat("c", 82),
	}
	got, err := embedder.BatchEmbed(context.Background(), texts)
	require.NoError(t, err)
	assert.Equal(t, [][]float32{
		{80, 'a'},
		{81, 'b'},
		{82, 'c'},
	}, got)

	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Len(t, stub.requests, 2)
	assert.Len(t, stub.requests[0].Inputs, 2)
	assert.Len(t, stub.requests[1].Inputs, 1)
	for _, req := range stub.requests {
		total := 0
		for _, input := range req.Inputs {
			total += estimateOllamaEmbedTokens(input)
		}
		assert.LessOrEqual(t, total, 170)
	}
}

func TestOllamaEmbeddingExactBudgetStaysInOneRequest(t *testing.T) {
	stub, url := newOllamaEmbedStub(t)
	embedder, err := newEmbedder(Config{
		Source:      types.ModelSourceLocal,
		ModelName:   "bge-m3:latest",
		Dimensions:  2,
		ExtraConfig: map[string]string{"max_batch_tokens": "168"},
	}, nil, ollamaTestService(t, url))
	require.NoError(t, err)

	texts := []string{strings.Repeat("a", 80), strings.Repeat("b", 80)}
	got, err := embedder.BatchEmbed(context.Background(), texts)
	require.NoError(t, err)
	assert.Equal(t, [][]float32{{80, 'a'}, {80, 'b'}}, got)

	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Len(t, stub.requests, 1)
	assert.Len(t, stub.requests[0].Inputs, 2)
}

func TestOllamaEmbeddingRejectsOversizedInputBeforeCallingProvider(t *testing.T) {
	stub, url := newOllamaEmbedStub(t)
	embedder, err := newEmbedder(Config{
		Source:      types.ModelSourceLocal,
		ModelName:   "bge-m3:latest",
		ExtraConfig: map[string]string{"max_batch_tokens": "100"},
	}, nil, ollamaTestService(t, url))
	require.NoError(t, err)

	_, err = embedder.BatchEmbed(context.Background(), []string{
		strings.Repeat("a", 80),
		strings.Repeat("中", 120),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "embedding input 1")
	assert.Contains(t, err.Error(), "124")
	assert.Contains(t, err.Error(), "max_batch_tokens")

	stub.mu.Lock()
	defer stub.mu.Unlock()
	assert.Zero(t, stub.embedCalls, "an input that cannot fit must be rejected without a provider request")
}

func TestOllamaEmbeddingTruncationCapAllowsLongInputWithinBudget(t *testing.T) {
	stub, url := newOllamaEmbedStub(t)
	embedder, err := newEmbedder(Config{
		Source:               types.ModelSourceLocal,
		ModelName:            "bge-m3:latest",
		Dimensions:           2,
		TruncatePromptTokens: 60,
		ExtraConfig:          map[string]string{"max_batch_tokens": "100"},
	}, nil, ollamaTestService(t, url))
	require.NoError(t, err)

	texts := []string{strings.Repeat("中", 300), strings.Repeat("文", 300)}
	got, err := embedder.BatchEmbed(context.Background(), texts)
	require.NoError(t, err)
	assert.Equal(t, [][]float32{{300, '中'}, {300, '文'}}, got)

	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Len(t, stub.requests, 2, "each truncated input consumes 60 of the 100-token budget")
	for _, req := range stub.requests {
		require.Len(t, req.Inputs, 1)
		assert.Equal(t, float64(60), req.Options["num_ctx"])
	}
}

func TestOllamaEmbeddingTruncateAboveBudgetDoesNotAllowOversizedInput(t *testing.T) {
	stub, url := newOllamaEmbedStub(t)
	embedder, err := newEmbedder(Config{
		Source:               types.ModelSourceLocal,
		ModelName:            "bge-m3:latest",
		TruncatePromptTokens: 150,
		ExtraConfig:          map[string]string{"max_batch_tokens": "100"},
	}, nil, ollamaTestService(t, url))
	require.NoError(t, err)

	_, err = embedder.BatchEmbed(context.Background(), []string{strings.Repeat("中", 120)})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "embedding input 0")
	stub.mu.Lock()
	defer stub.mu.Unlock()
	assert.Zero(t, stub.embedCalls)
}

func TestOllamaEmbeddingPoolSplitsCountBatchesByDefaultTokenBudget(t *testing.T) {
	stub, url := newOllamaEmbedStub(t)
	svc := ollamaTestService(t, url)
	t.Setenv("BATCH_EMBED_SIZE", "8")
	pool, err := ants.NewPool(2)
	require.NoError(t, err)
	t.Cleanup(pool.Release)
	embedder, err := NewEmbedder(Config{
		Source:     types.ModelSourceLocal,
		ModelName:  "bge-m3:latest",
		Dimensions: 2,
	}, NewBatchEmbedder(pool), svc)
	require.NoError(t, err)

	texts := make([]string, 8)
	for i := range texts {
		texts[i] = strings.Repeat("中", 512+i)
	}
	got, err := embedder.BatchEmbedWithPool(context.Background(), embedder, texts)
	require.NoError(t, err)
	expected := make([][]float32, len(texts))
	for i := range texts {
		expected[i] = []float32{float32(512 + i), '中'}
	}
	assert.Equal(t, expected, got)

	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Len(t, stub.requests, 3)
	assert.Len(t, stub.requests[0].Inputs, 3)
	assert.Len(t, stub.requests[1].Inputs, 3)
	assert.Len(t, stub.requests[2].Inputs, 2)
	for _, req := range stub.requests {
		total := 0
		for _, input := range req.Inputs {
			total += estimateOllamaEmbedTokens(input)
		}
		assert.LessOrEqual(t, total, defaultOllamaEmbedBatchTokens)
	}
}

func TestOllamaEmbeddingPoolRejectsOversizedInputWithoutProviderCall(t *testing.T) {
	stub, url := newOllamaEmbedStub(t)
	svc := ollamaTestService(t, url)
	t.Setenv("BATCH_EMBED_SIZE", "2")
	pool, err := ants.NewPool(1)
	require.NoError(t, err)
	t.Cleanup(pool.Release)
	embedder, err := NewEmbedder(Config{
		Source:      types.ModelSourceLocal,
		ModelName:   "bge-m3:latest",
		Dimensions:  2,
		ExtraConfig: map[string]string{"max_batch_tokens": "100"},
	}, NewBatchEmbedder(pool), svc)
	require.NoError(t, err)

	_, err = embedder.BatchEmbedWithPool(context.Background(), embedder, []string{
		"ok",
		strings.Repeat("中", 120),
		"also-ok",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "embedding input 1")

	stub.mu.Lock()
	defer stub.mu.Unlock()
	assert.Zero(t, stub.embedCalls, "the pool must not send an oversized batch or queued siblings")
}

func TestEstimateOllamaEmbedTokensIsConservative(t *testing.T) {
	cases := map[string]int{
		"":       4,
		"abcd":   8,
		"中文字":    7,
		"!!!!":   8,
		"😀":      8,
		"abc中文!": 10,
	}
	for input, want := range cases {
		assert.Equal(t, want, estimateOllamaEmbedTokens(input), "input=%q", input)
	}
}

func TestOllamaEmbeddingRejectsInvalidMaxBatchTokens(t *testing.T) {
	for _, raw := range []string{"0", "-1", "not-a-number"} {
		t.Run(raw, func(t *testing.T) {
			_, err := newEmbedder(Config{
				Source:      types.ModelSourceLocal,
				ModelName:   "bge-m3:latest",
				ExtraConfig: map[string]string{"max_batch_tokens": raw},
			}, nil, nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "max_batch_tokens")
		})
	}
}
