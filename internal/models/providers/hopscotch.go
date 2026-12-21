// Package providers registers the Hopscotch router.
//
// Facts (https://docs.hopscotchlabs.ai/integrations/overview, checked
// against https://api.hopscotchlabs.ai/v1 on 2026-12-14):
//   - one OpenAI-compatible base URL serves chat completions; model ids name
//     the serving provider as `provider/model` (z-ai/glm-5.3,
//     google-aistudio/gemini-4-neon) and a bare id is rejected with 400
//     model_id_not_pinned;
//   - the output cap is `max_tokens`; z-ai/glm-5.3 ignores
//     `max_completion_tokens`;
//   - thinking is a flat `reasoning_effort` string. Hopscotch drops it for
//     anthropic/* ids, so it is a hint rather than a switch there;
//   - Hopscotch also serves POST /v1/embeddings, but only chat is registered
//     here for now.
package providers

import (
	_ "embed"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

//go:embed assets/hopscotch.svg
var hopscotchIcon []byte

// HopscotchID is the provider identifier stored on model rows.
const HopscotchID = "hopscotch"

// HopscotchBaseURL is the OpenAI-compatible router endpoint.
const HopscotchBaseURL = "https://api.hopscotchlabs.ai/v1"

func newHopscotchProvider() *Definition {
	return &Definition{
		ID:           HopscotchID,
		Name:         "Hopscotch",
		Names:        map[string]string{"zh-CN": "Hopscotch"},
		Description:  "z-ai/glm-5.3, google-aistudio/gemini-4-neon, anthropic/claude-sonnet-5-5, etc.",
		Website:      "https://hopscotchlabs.ai",
		Icon:         hopscotchIcon,
		API:          api.APIOpenAICompletions,
		Order:        43,
		RequiresAuth: true,
		Auth:         AuthBearer,
		URLPatterns:  []string{"api.hopscotchlabs.ai"},
		DefaultBaseURLs: map[types.ModelType]string{
			types.ModelTypeKnowledgeQA: HopscotchBaseURL,
		},
		ModelTypes: []types.ModelType{types.ModelTypeKnowledgeQA},
		Compat: VendorCompat{
			OpenAICompletions: api.OpenAICompletionsCompat{
				MaxTokensField:          api.Ptr("max_tokens"),
				ThinkingFormat:          api.Ptr(api.ThinkingFormatOpenAI),
				SupportsReasoningEffort: api.Ptr(true),
			},
		},
	}
}
