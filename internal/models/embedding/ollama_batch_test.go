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
	"testing/synctest"
	"time"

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
	mu          sync.Mutex
	requests    []ollamaEmbedRequest
	embedCalls  int
	failSubstr  string
	failStatus  int
	failMessage string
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
			failSubstr, failStatus, failMessage := stub.failSubstr, stub.failStatus, stub.failMessage
			stub.mu.Unlock()
			if failSubstr != "" {
				for _, input := range body.Input {
					if strings.Contains(input, failSubstr) {
						if failStatus == 0 {
							failStatus = http.StatusBadRequest
						}
						w.WriteHeader(failStatus)
						_, _ = fmt.Fprintf(w, `{"error":%q}`, failMessage)
						return
					}
				}
			}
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
			total += estimateEmbedBatchTokens(input)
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

func TestOllamaEmbeddingIsolatesEstimatedOverBudgetInput(t *testing.T) {
	stub, url := newOllamaEmbedStub(t)
	embedder, err := newEmbedder(Config{
		Source:      types.ModelSourceLocal,
		ModelName:   "bge-m3:latest",
		Dimensions:  2,
		ExtraConfig: map[string]string{"max_batch_tokens": "100"},
	}, nil, ollamaTestService(t, url))
	require.NoError(t, err)

	texts := []string{
		strings.Repeat("a", 80),
		strings.Repeat("中", 120),
	}
	got, err := embedder.BatchEmbed(context.Background(), texts)
	require.NoError(t, err)
	assert.Equal(t, [][]float32{{80, 'a'}, {120, '中'}}, got)

	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Len(t, stub.requests, 2, "the over-budget input must be isolated, not rejected")
	assert.Equal(t, []string{texts[0]}, stub.requests[0].Inputs)
	assert.Equal(t, []string{texts[1]}, stub.requests[1].Inputs)
}

func TestOllamaEmbeddingDoesNotRejectSingleASCIIInputByEstimate(t *testing.T) {
	stub, url := newOllamaEmbedStub(t)
	embedder, err := newEmbedder(Config{
		Source:     types.ModelSourceLocal,
		ModelName:  "bge-m3:latest",
		Dimensions: 2,
	}, nil, ollamaTestService(t, url))
	require.NoError(t, err)

	long := strings.Repeat("a", 1597)
	got, err := embedder.BatchEmbed(context.Background(), []string{long})
	require.NoError(t, err)
	assert.Equal(t, [][]float32{{1597, 'a'}}, got)

	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Len(t, stub.requests, 1, "an estimate above the packing budget must not refuse the only input")
	assert.Equal(t, []string{long}, stub.requests[0].Inputs)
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

func TestOllamaEmbeddingTruncationCapAboveBudgetStillSendsSoloInput(t *testing.T) {
	stub, url := newOllamaEmbedStub(t)
	embedder, err := newEmbedder(Config{
		Source:               types.ModelSourceLocal,
		ModelName:            "bge-m3:latest",
		Dimensions:           2,
		TruncatePromptTokens: 150,
		ExtraConfig:          map[string]string{"max_batch_tokens": "100"},
	}, nil, ollamaTestService(t, url))
	require.NoError(t, err)

	got, err := embedder.BatchEmbed(context.Background(), []string{strings.Repeat("中", 120)})
	require.NoError(t, err)
	assert.Equal(t, [][]float32{{120, '中'}}, got)
	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Len(t, stub.requests, 1)
	assert.Equal(t, float64(150), stub.requests[0].Options["num_ctx"])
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
			total += estimateEmbedBatchTokens(input)
		}
		assert.LessOrEqual(t, total, defaultEmbedBatchTokens)
	}
}

func TestOllamaEmbeddingPoolSendsEstimatedOverBudgetInputAlone(t *testing.T) {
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

	texts := []string{
		"ok",
		strings.Repeat("中", 120),
		"also-ok",
	}
	got, err := embedder.BatchEmbedWithPool(context.Background(), embedder, texts)
	require.NoError(t, err)
	assert.Equal(t, [][]float32{{2, 'o'}, {120, '中'}, {7, 'a'}}, got)

	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Len(t, stub.requests, 3)
	assert.Equal(t, []string{texts[0]}, stub.requests[0].Inputs)
	assert.Equal(t, []string{texts[1]}, stub.requests[1].Inputs)
	assert.Equal(t, []string{texts[2]}, stub.requests[2].Inputs)
}

func TestOllamaEmbeddingPoolPreservesOriginalInputIndexOnLaterBatchError(t *testing.T) {
	stub, url := newOllamaEmbedStub(t)
	stub.failSubstr = "FAIL-ME"
	stub.failStatus = http.StatusBadRequest
	stub.failMessage = "input is too large"
	svc := ollamaTestService(t, url)
	t.Setenv("BATCH_EMBED_SIZE", "2")
	pool, err := ants.NewPool(1)
	require.NoError(t, err)
	t.Cleanup(pool.Release)
	embedder, err := NewEmbedder(Config{
		Source:     types.ModelSourceLocal,
		ModelName:  "bge-m3:latest",
		Dimensions: 2,
	}, NewBatchEmbedder(pool), svc)
	require.NoError(t, err)

	_, err = embedder.BatchEmbedWithPool(context.Background(), embedder, []string{"ok", "ok", "FAIL-ME"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "embedding input 2")
	assert.NotContains(t, err.Error(), "embedding input 0")

	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Len(t, stub.requests, 2)
	assert.Equal(t, []string{"ok", "ok"}, stub.requests[0].Inputs)
	assert.Equal(t, []string{"FAIL-ME"}, stub.requests[1].Inputs)
}

func TestEstimateEmbedBatchTokensIsConservative(t *testing.T) {
	cases := map[string]int{
		"":       4,
		"abcd":   8,
		"中文字":    7,
		"!!!!":   8,
		"😀":      8,
		"abc中文!": 10,
	}
	for input, want := range cases {
		assert.Equal(t, want, estimateEmbedBatchTokens(input), "input=%q", input)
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

type openAIEmbeddingStub struct {
	mu       sync.Mutex
	requests [][]string
}

func newOpenAIEmbeddingStub(t *testing.T) (*openAIEmbeddingStub, string) {
	t.Helper()
	stub := &openAIEmbeddingStub{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/embeddings" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		stub.mu.Lock()
		stub.requests = append(stub.requests, append([]string(nil), body.Input...))
		stub.mu.Unlock()

		parts := make([]string, 0, len(body.Input))
		for i, input := range body.Input {
			runes := []rune(input)
			first := 0
			if len(runes) > 0 {
				first = int(runes[0])
			}
			parts = append(parts, fmt.Sprintf(`{"index":%d,"embedding":[%d,%d]}`, i, len(runes), first))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"data":[%s]}`, strings.Join(parts, ","))
	}))
	t.Cleanup(server.Close)
	return stub, server.URL
}

func TestOllamaEndpointDetection(t *testing.T) {
	t.Setenv("OLLAMA_BASE_URL", "https://gateway.example/team-a/")
	assert.True(t, isOllamaEndpoint("http://ollama:11434/v1"))
	assert.True(t, isOllamaEndpoint("http://localhost:11434/v1"))
	assert.True(t, isOllamaEndpoint("http://ollama/v1"))
	assert.True(t, isOllamaEndpoint("https://gateway.example/team-a/v1/"))
	assert.False(t, isOllamaEndpoint("https://gateway.example/team-b/v1"))
	assert.False(t, isOllamaEndpoint("https://api.example/ollama:11434/v1"))
}

func TestRemoteEmbeddingPreservesVendorBatchesByDefault(t *testing.T) {
	allowLoopback(t)
	t.Setenv("OLLAMA_BASE_URL", "")
	t.Setenv("BATCH_EMBED_SIZE", "8")
	pool, err := ants.NewPool(1)
	require.NoError(t, err)
	t.Cleanup(pool.Release)
	stub, url := newOpenAIEmbeddingStub(t)
	model, err := NewEmbedder(Config{
		Source: types.ModelSourceRemote, Provider: "openai", BaseURL: url + "/v1",
		ModelName: "text-embedding-3-small", APIKey: "test-key",
	}, NewBatchEmbedder(pool), nil)
	require.NoError(t, err)
	texts := make([]string, 8)
	for i := range texts {
		texts[i] = strings.Repeat("plain English. ", 70)
	}
	got, err := model.BatchEmbedWithPool(t.Context(), model, texts)
	require.NoError(t, err)
	require.Len(t, got, len(texts))
	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Len(t, stub.requests, 1)
	require.Equal(t, texts, stub.requests[0])
}

func TestOverBudgetRequestHonorsCallerDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		batch := planEmbedBatches([]string{strings.Repeat("中", 2200)}, defaultEmbedBatchTokens, 0)[0]
		stall := func(ctx context.Context) (int, error) {
			<-ctx.Done()
			return 0, ctx.Err()
		}
		start := time.Now()
		_, err := runEmbedBatch(t.Context(), batch, defaultEmbedBatchTokens, 0, stall)
		require.ErrorIs(t, err, ErrOverBudgetTimeout)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, overBudgetTimeout, time.Since(start))

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err = runEmbedBatch(ctx, batch, defaultEmbedBatchTokens, 0, stall)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.NotErrorIs(t, err, ErrOverBudgetTimeout)
	})
}

func TestRemoteOllamaDoesNotRelyOnGatewayTruncation(t *testing.T) {
	allowLoopback(t)
	stub, url := newOpenAIEmbeddingStub(t)
	t.Setenv("OLLAMA_BASE_URL", url)
	// The generic gateway can send a vLLM truncation hint which the
	// OpenAI-compatible endpoint need not implement.
	model, err := newEmbedder(Config{
		Source: types.ModelSourceRemote, Provider: "generic", BaseURL: url + "/v1",
		ModelName: "bge-m3", TruncatePromptTokens: 511,
	}, nil, nil)
	require.NoError(t, err)
	long := strings.Repeat("中", 2200)
	got, err := model.BatchEmbed(t.Context(), []string{"first", long, "last"})
	require.NoError(t, err)
	require.Equal(t, [][]float32{{5, 'f'}, {2200, '中'}, {4, 'l'}}, got)
	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Len(t, stub.requests, 3)
	require.Equal(t, []string{long}, stub.requests[1])
}

func TestOpenAICompatibleEmbeddingPoolHonorsTokenBudget(t *testing.T) {
	stub, url := newOpenAIEmbeddingStub(t)
	allowLoopback(t)
	t.Setenv("BATCH_EMBED_SIZE", "8")
	pool, err := ants.NewPool(2)
	require.NoError(t, err)
	t.Cleanup(pool.Release)
	embedder, err := NewEmbedder(Config{
		Source:      types.ModelSourceRemote,
		Provider:    "openai",
		BaseURL:     url + "/v1",
		ModelName:   "bge-m3",
		APIKey:      "test-key",
		ExtraConfig: map[string]string{"max_batch_tokens": "1600"},
	}, NewBatchEmbedder(pool), nil)
	require.NoError(t, err)

	texts := make([]string, 8)
	expected := make([][]float32, len(texts))
	for i := range texts {
		r := rune(0x4e2d + i)
		texts[i] = strings.Repeat(string(r), 512)
		expected[i] = []float32{512, float32(r)}
	}
	got, err := embedder.BatchEmbedWithPool(context.Background(), embedder, texts)
	require.NoError(t, err)
	assert.Equal(t, expected, got)

	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Len(t, stub.requests, 3)
	assert.Len(t, stub.requests[0], 3)
	assert.Len(t, stub.requests[1], 3)
	assert.Len(t, stub.requests[2], 2)
	for _, request := range stub.requests {
		total := 0
		for _, input := range request {
			total += estimateEmbedBatchTokens(input)
		}
		assert.LessOrEqual(t, total, 1600)
	}
}

func TestOpenAICompatibleEmbeddingIsolatesOverBudgetInput(t *testing.T) {
	stub, url := newOpenAIEmbeddingStub(t)
	allowLoopback(t)
	embedder, err := newEmbedder(Config{
		Source:      types.ModelSourceRemote,
		Provider:    "openai",
		BaseURL:     url + "/v1",
		ModelName:   "bge-m3",
		APIKey:      "test-key",
		ExtraConfig: map[string]string{"max_batch_tokens": "1600"},
	}, nil, nil)
	require.NoError(t, err)

	texts := []string{"short", strings.Repeat("中", 2200), "also-short"}
	got, err := embedder.BatchEmbed(context.Background(), texts)
	require.NoError(t, err)
	assert.Equal(t, [][]float32{{5, 's'}, {2200, '中'}, {10, 'a'}}, got)

	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Len(t, stub.requests, 3, "the OpenAI-compatible path must use the token-budget planner")
	assert.Equal(t, []string{texts[0]}, stub.requests[0])
	assert.Equal(t, []string{texts[1]}, stub.requests[1])
	assert.Equal(t, []string{texts[2]}, stub.requests[2])
}
