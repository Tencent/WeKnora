// Package providers registers Morse's OpenAI-compatible inference API.
//
// Facts (checked against https://inference.trymorse.ai/v1 on 2026-12-01):
//   - one base URL serves chat completions; model ids are always
//     `vendor/model` (z-ai/glm-5.3-uncensored), as listed by the public
//     GET /v1/models, which also reports each model's label, context
//     window, output cap, input modalities and accepted reasoning efforts;
//   - the output cap is `max_tokens`;
//   - thinking is a flat `reasoning_effort` string. The accepted values
//     are listed per model in GET /v1/models: DeepSeek V4.1 Flash and
//     Kimi K3.1 Pro take none, low, high and max; GLM-5.3 and GLM-5.3
//     Flash take low, high and max; MiMo V2.6 Flash takes none and high;
//     Gemma 4 26B A4B takes high; Hy4 always reasons and takes no
//     reasoning_effort. The vendor map below covers the none/low/high/max
//     models, and overrides.json narrows the rest;
//   - image input in chat works on every cataloged model except GLM-5.3
//     and Hy4, so VLM shares the same base URL.
package providers

import (
	_ "embed"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

//go:embed assets/morse.svg
var morseIcon []byte

// MorseID is the provider identifier stored on model rows.
const MorseID = "morse"

// MorseBaseURL is the OpenAI-compatible inference endpoint.
const MorseBaseURL = "https://inference.trymorse.ai/v1"

func newMorseProvider() *Definition {
	return &Definition{
		ID:    MorseID,
		Name:  "Morse",
		Names: map[string]string{"zh-CN": "Morse"},
		Description: "z-ai/glm-5.3-uncensored, deepseek-ai/deepseek-v4.1-flash-uncensored, " +
			"moonshotai/kimi-k3.1-pro-uncensored, etc.",
		Website:      "https://trymorse.ai/inference",
		Icon:         morseIcon,
		API:          api.APIOpenAICompletions,
		Order:        54,
		RequiresAuth: true,
		Auth:         AuthBearer,
		URLPatterns:  []string{"inference.trymorse.ai"},
		DefaultBaseURLs: map[types.ModelType]string{
			types.ModelTypeKnowledgeQA: MorseBaseURL,
			types.ModelTypeVLLM:        MorseBaseURL,
		},
		ModelTypes: []types.ModelType{
			types.ModelTypeKnowledgeQA,
			types.ModelTypeVLLM,
		},
		Compat: VendorCompat{
			OpenAICompletions: api.OpenAICompletionsCompat{
				MaxTokensField:          api.Ptr("max_tokens"),
				ThinkingFormat:          api.Ptr(api.ThinkingFormatOpenAI),
				SupportsReasoningEffort: api.Ptr(true),
			},
		},
		// The ladder Morse accepts on most models is none, low, high and
		// max; the in-between rungs round to the nearest accepted value.
		ThinkingLevels: api.ThinkingLevelMap{
			api.ReasoningOff:     api.StringPtr("none"),
			api.ReasoningMinimal: api.StringPtr("low"),
			api.ReasoningLow:     api.StringPtr("low"),
			api.ReasoningMedium:  api.StringPtr("high"),
			api.ReasoningHigh:    api.StringPtr("high"),
			api.ReasoningXHigh:   api.StringPtr("max"),
			api.ReasoningMax:     api.StringPtr("max"),
		},
	}
}
