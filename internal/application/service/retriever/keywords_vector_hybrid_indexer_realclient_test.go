package retriever

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	openaiembeddings "github.com/Tencent/WeKnora/internal/models/api/openaiembeddings"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
)

// The JSON decoders behind the OpenAI-compatible embedding clients reject
// NaN and Inf in a reply, but an all-zero vector (e.g. a provider answering
// `"embedding": [0, 0, ...]` or a null-filled array on a lenient gateway)
// decodes fine and reaches the write path. This test drives that reachable
// case through a real embedding client against a fake provider, then asserts
// the retriever retries the window once and skips the still-unusable row
// instead of persisting it.

// clientEmbedder adapts one protocol client to the embedding.Embedder
// interface the retriever consumes, the same way the production
// protocolEmbedder does, minus the catalog-driven pieces.
type clientEmbedder struct {
	embedding.EmbedderPooler
	client *openaiembeddings.Client
}

func (e *clientEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	vectors, err := e.client.Embed(ctx, []string{text}, api.EmbedDocument)
	if err != nil {
		return nil, err
	}
	if len(vectors) == 0 {
		return nil, nil
	}
	return vectors[0], nil
}

func (e *clientEmbedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	return e.client.Embed(ctx, texts, api.EmbedDocument)
}

func (e *clientEmbedder) BatchEmbedWithPool(
	ctx context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	return e.BatchEmbed(ctx, texts)
}

func (e *clientEmbedder) GetModelName() string { return "fake-openai" }
func (e *clientEmbedder) GetDimensions() int   { return 0 }
func (e *clientEmbedder) GetModelID() string   { return "fake-openai" }

func TestBatchIndexSkipsAllZeroVectorsFromARealClient(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&requests, 1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{
				{"object": "embedding", "embedding": []float64{0, 0, 0}, "index": 0},
				{"object": "embedding", "embedding": []float64{0.1, 0.2, 0.3}, "index": 1},
			},
			"model": "m",
			"usage": map[string]int{"prompt_tokens": 4, "total_tokens": 4},
		})
	}))
	defer server.Close()

	client := openaiembeddings.New(openaiembeddings.Config{
		Endpoint: api.Endpoint{BaseURL: server.URL, Model: "m", Auth: api.BearerAuth("k")},
		Retry:    api.RetryPolicy{},
	})
	embedder := &clientEmbedder{client: client}
	repo := &countingRepository{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
	err := service.BatchIndex(context.Background(), embedder, []*types.IndexInfo{
		{Content: "zero vector row", SourceID: "source-zero", ChunkID: "chunk-zero"},
		{Content: "healthy row", SourceID: "source-good", ChunkID: "chunk-good"},
	}, []types.RetrieverType{types.VectorRetrieverType})
	if err != nil {
		t.Fatalf("BatchIndex must skip the all-zero row, not fail: %v", err)
	}
	if repo.batch != 1 {
		t.Fatalf("BatchIndex must save only the healthy row, got %d batch saves", repo.batch)
	}
	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Fatalf("BatchIndex must embed the window once more before skipping, got %d requests", got)
	}
}
