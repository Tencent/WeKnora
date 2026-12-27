package embedding

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/utils/ollama"
	ollamaapi "github.com/ollama/ollama/api"
)

// OllamaEmbedder implements text vectorization functionality using Ollama
type OllamaEmbedder struct {
	modelName                 string
	truncatePromptTokens      int
	ollamaService             *ollama.OllamaService
	dimensions                int
	modelID                   string
	supportsDimensionOverride bool
	keepAlive                 *ollamaapi.Duration
	batchTokenBudget          int
	EmbedderPooler
}

// parseOllamaEmbeddingKeepAlive leaves the server policy untouched when unset.
// A finite duration is preferred; -1 and 0 retain Ollama's explicit pin/unload
// semantics. Do not silently turn a malformed negative duration into a pin.
func parseOllamaEmbeddingKeepAlive(value string) (*ollamaapi.Duration, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	if value == "-1" {
		return &ollamaapi.Duration{Duration: -1}, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration < 0 {
		return nil, fmt.Errorf("invalid Ollama embedding keep_alive: use a non-negative duration (e.g. 30m), 0, or -1")
	}
	return &ollamaapi.Duration{Duration: duration}, nil
}

// OllamaEmbedRequest represents an Ollama embedding request
type OllamaEmbedRequest struct {
	Model                string `json:"model"`
	Prompt               string `json:"prompt"`
	TruncatePromptTokens int    `json:"truncate_prompt_tokens"`
}

// OllamaEmbedResponse represents an Ollama embedding response
type OllamaEmbedResponse struct {
	Embedding []float32 `json:"embedding"`
}

// NewOllamaEmbedder creates a new Ollama embedder
func NewOllamaEmbedder(baseURL,
	modelName string,
	truncatePromptTokens int,
	dimensions int,
	modelID string,
	pooler EmbedderPooler,
	ollamaService *ollama.OllamaService,
) (*OllamaEmbedder, error) {
	if modelName == "" {
		modelName = "nomic-embed-text"
	}

	return &OllamaEmbedder{
		modelName:            modelName,
		truncatePromptTokens: truncatePromptTokens,
		ollamaService:        ollamaService,
		EmbedderPooler:       pooler,
		dimensions:           dimensions,
		modelID:              modelID,
		batchTokenBudget:     defaultEmbedBatchTokens,
	}, nil
}

// ensureModelAvailable ensures that the model is available
func (e *OllamaEmbedder) ensureModelAvailable(ctx context.Context) error {
	logger.GetLogger(ctx).Infof("Ensuring model %s is available", e.modelName)
	return e.ollamaService.EnsureModelAvailable(ctx, e.modelName)
}

func (e *OllamaEmbedder) SetSupportsDimensionOverride(supported bool) {
	e.supportsDimensionOverride = supported
}

// Embed converts text to vector
func (e *OllamaEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	embedding, err := e.BatchEmbed(ctx, []string{text})
	if err != nil {
		return nil, fmt.Errorf("failed to embed text: %w", err)
	}

	if len(embedding) == 0 {
		return nil, fmt.Errorf("failed to embed text: %w", err)
	}

	return embedding[0], nil
}

// BatchEmbed converts multiple texts to vectors in batch
func (e *OllamaEmbedder) BatchEmbed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}

	// Plan before touching the provider so sub-batches preserve input order and
	// stay within the estimated token budget. A single input whose estimate
	// exceeds the budget stays in its own batch; the provider decides whether it
	// is actually too large rather than this estimate rejecting valid text.
	budget := e.batchTokenBudget
	if budget <= 0 {
		budget = defaultEmbedBatchTokens
	}
	batches := planEmbedBatches(texts, budget, e.truncatePromptTokens)

	// Ensure model is available
	if err := e.ensureModelAvailable(ctx); err != nil {
		return nil, err
	}

	startTime := time.Now()
	out := make([][]float32, len(texts))
	for _, batch := range batches {
		// Create request
		req := &ollamaapi.EmbedRequest{
			Model:     e.modelName,
			Input:     batch.Items,
			KeepAlive: e.keepAlive,
			Options:   make(map[string]interface{}),
		}
		if e.supportsDimensionOverride && e.dimensions > 0 {
			req.Dimensions = e.dimensions
		}

		// Set truncation parameters.
		//
		// truncate_prompt_tokens > 0 caps the input at that many tokens (num_ctx).
		// truncate_prompt_tokens == 0 means "no explicit cap", the same meaning the
		// OpenAI-compatible client gives it: Ollama truncates at the model's own
		// context instead of failing on long input. Previously 0 was silently turned
		// into 511, so long-context embedders such as bge-m3 (8192) only ever saw the
		// first 511 tokens of each chunk. Chunks that share their first 511 tokens
		// (table rows under the same header, repeated templates) then received
		// identical vectors, which hurts exact search and HNSW recall alike.
		truncate := true
		req.Truncate = &truncate
		if e.truncatePromptTokens > 0 {
			req.Options["num_ctx"] = e.truncatePromptTokens
		}

		// Send request. Sub-batches are sent serially; BatchEmbedWithPool and
		// the per-model concurrency gate already bound how many pool calls run
		// at once, and fanning out again here would multiply that concurrency.
		resp, err := api.RunBatch(ctx, "", batch.Items, 0, func(sub context.Context) (*ollamaapi.EmbedResponse, error) {
			answer, err := e.ollamaService.Embeddings(sub, req)
			if answer != nil {
				api.EmbeddingUsage{Prompt: answer.PromptEvalCount}.Record(sub)
			}
			return answer, err
		})
		if err != nil {
			return nil, annotateEmbeddingBatchError(
				batch.Start, len(batch.Items),
				fmt.Errorf("failed to get embedding vectors: %w", err),
			)
		}
		if resp == nil || len(resp.Embeddings) != len(batch.Items) {
			got := 0
			if resp != nil {
				got = len(resp.Embeddings)
			}
			return nil, annotateEmbeddingBatchError(
				batch.Start, len(batch.Items),
				fmt.Errorf(
					"failed to get embedding vectors: Ollama returned %d vectors for %d inputs",
					got, len(batch.Items),
				),
			)
		}
		copy(out[batch.Start:], resp.Embeddings)
	}

	logger.GetLogger(ctx).Debugf("Embedding vector retrieval took: %v", time.Since(startTime))
	return out, nil
}

// GetModelName returns the model name
func (e *OllamaEmbedder) GetModelName() string {
	return e.modelName
}

// GetDimensions returns the vector dimensions
func (e *OllamaEmbedder) GetDimensions() int {
	return e.dimensions
}

// GetModelID returns the model ID
func (e *OllamaEmbedder) GetModelID() string {
	return e.modelID
}
