// Package providers registers BullModel's OpenAI-compatible API gateway.
//
// Facts (https://www.bullmodel.com and the issue's verified endpoint):
//   - chat completions and embeddings share https://api.bullmodel.com/v1;
//   - authentication is a standard Authorization: Bearer <API_KEY>;
//   - GET /v1/models provides dynamic model discovery.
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
	}
}
