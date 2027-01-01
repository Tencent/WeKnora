// Package providers registers BullModel's OpenAI-compatible API gateway.
//
// Facts (https://www.bullmodel.com and the issue's verified endpoint):
//   - chat completions and embeddings share https://api.bullmodel.com/v1;
//   - authentication is a standard Authorization: Bearer <API_KEY>;
//   - GET /v1/models provides dynamic model discovery;
//   - the gateway exposes OpenAI-compatible chat and embeddings parameters:
//     thinking is graded with `reasoning_effort` (`none`, low through max),
//     embeddings accept `encoding_format` and `dimensions`, and the output
//     cap defaults to `max_tokens` for its mixed upstream catalog. OpenAI
//     reasoning families override the cap to `max_completion_tokens` and drop
//     sampling parameters in the model catalog entries below.
package providers

import (
	_ "embed"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

//go:embed assets/bullmodel.svg
var bullmodelIcon []byte

// BullModelID is the provider identifier stored on model rows.
const BullModelID = "bullmodel"

// BullModelBaseURL is the OpenAI-compatible gateway endpoint.
const BullModelBaseURL = "https://api.bullmodel.com/v1"

func newBullModelProvider() *Definition {
	return &Definition{
		ID:           BullModelID,
		Name:         "BullModel",
		Names:        map[string]string{"zh-CN": "BullModel"},
		Description:  "gpt-5, claude-sonnet-4-6, gemini-2.5-pro, deepseek-v3.2, Qwen, etc.",
		Website:      "https://www.bullmodel.com",
		Icon:         bullmodelIcon,
		API:          api.APIOpenAICompletions,
		Order:        54,
		RequiresAuth: true,
		Auth:         AuthBearer,
		URLPatterns:  []string{"api.bullmodel.com", "bullmodel.com"},
		DefaultBaseURLs: map[types.ModelType]string{
			types.ModelTypeKnowledgeQA: BullModelBaseURL,
			types.ModelTypeEmbedding:   BullModelBaseURL,
		},
		ModelTypes: []types.ModelType{
			types.ModelTypeKnowledgeQA,
			types.ModelTypeEmbedding,
		},
		Compat: VendorCompat{
			Embeddings: api.EmbeddingsCompat{
				SendEncodingFormat: api.Ptr(true),
				DimensionsField:    api.Ptr("dimensions"),
			},
			OpenAICompletions: api.OpenAICompletionsCompat{
				MaxTokensField:          api.Ptr("max_tokens"),
				ThinkingFormat:          api.Ptr(api.ThinkingFormatOpenAI),
				SupportsReasoningEffort: api.Ptr(true),
			},
		},
		ThinkingLevels: api.ThinkingLevelMap{
			api.ReasoningOff:   api.StringPtr("none"),
			api.ReasoningXHigh: api.StringPtr("xhigh"),
			api.ReasoningMax:   api.StringPtr("max"),
		},
	}
}
