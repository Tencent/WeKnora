// Package providers registers the local Rapid-MLX inference server for Apple Silicon.
//
// Facts (https://github.com/raullenchai/Rapid-MLX):
//   - `rapid-mlx serve` binds 127.0.0.1 and takes the first free port from
//     8000; the docs pin `--port 8000`, hence http://127.0.0.1:8000/v1.
//     URL detection only matches the product name: other local servers
//     also listen on port 8000. One base URL serves POST /v1/chat/completions,
//     POST /v1/embeddings, POST /v1/rerank and GET /v1/models.
//   - Authentication is optional. A server started with an API key expects
//     Authorization: Bearer <key>.
//   - Chat and vision-language models use chat completions. Chat accepts
//     max_tokens and max_completion_tokens, and thinking is switched with
//     chat_template_kwargs.enable_thinking.
//   - OpenAI-shaped embeddings accept encoding_format (float or base64)
//     and dimensions (truncates the vector, rejects a width above the model's).
//     The request schema forbids extra fields, including truncate_prompt_tokens.
//   - Cohere/Jina-shaped rerank takes model, query, string documents, top_n
//     and return_documents. It returns results with index, relevance_score,
//     and document.text, plus usage. Scores are sigmoid-normalized to 0..1.
//     The request schema rejects truncate_prompt_tokens.
//   - The catalog ships an empty list; deployments choose their own models.
package providers

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

//go:embed assets/rapidmlx.svg
var rapidMLXIcon []byte

// RapidMLXID is the provider identifier stored on model rows.
const RapidMLXID = "rapidmlx"

// RapidMLXBaseURL is the default OpenAI-compatible endpoint.
const RapidMLXBaseURL = "http://127.0.0.1:8000/v1"

func newRapidMLXProvider() *Definition {
	return &Definition{
		ID:           RapidMLXID,
		Name:         "Rapid-MLX",
		Names:        map[string]string{"zh-CN": "Rapid-MLX"},
		Description:  "Local models served by Rapid-MLX on Apple Silicon",
		Descriptions: map[string]string{"zh-CN": "使用 Rapid-MLX 在 Apple Silicon 本地运行的模型"},
		Website:      "https://github.com/raullenchai/Rapid-MLX",
		Icon:         rapidMLXIcon,
		API:          api.APIOpenAICompletions,
		Order:        62,
		RequiresAuth: false,
		Auth:         AuthBearer,
		URLPatterns:  []string{"rapid-mlx", "rapidmlx"},
		DefaultBaseURLs: map[types.ModelType]string{
			types.ModelTypeKnowledgeQA: RapidMLXBaseURL,
			types.ModelTypeEmbedding:   RapidMLXBaseURL,
			types.ModelTypeRerank:      RapidMLXBaseURL,
			types.ModelTypeVLLM:        RapidMLXBaseURL,
		},
		ModelTypes: []types.ModelType{
			types.ModelTypeKnowledgeQA,
			types.ModelTypeEmbedding,
			types.ModelTypeRerank,
			types.ModelTypeVLLM,
		},
		Compat: VendorCompat{
			Embeddings: api.EmbeddingsCompat{
				SendEncodingFormat: api.Ptr(true),
				DimensionsField:    api.Ptr("dimensions"),
			},
			Rerank: api.RerankCompat{
				ScoreScale: api.Ptr(api.ScoreProbability),
			},
			OpenAICompletions: api.OpenAICompletionsCompat{
				MaxTokensField: api.Ptr("max_tokens"),
				ThinkingFormat: api.Ptr(api.ThinkingFormatChatTemplateKwargs),
			},
		},
		Validate: func(cfg *Config) error {
			if cfg == nil {
				return fmt.Errorf("config is nil")
			}
			if strings.TrimSpace(cfg.BaseURL) == "" {
				return fmt.Errorf("base URL is required for Rapid-MLX provider")
			}
			if strings.TrimSpace(cfg.ModelName) == "" {
				return fmt.Errorf("model name is required")
			}
			return nil
		},
	}
}
