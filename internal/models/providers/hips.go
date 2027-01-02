// Package providers registers HIPS's OpenAI-compatible inference API.
//
// Facts (https://hips.com/docs):
//   - one base URL serves chat completions, embeddings and audio
//     transcriptions; model ids are listed by GET /v1/models;
//   - the output cap is `max_completion_tokens` (also `max_tokens`);
//   - thinking is a flat `reasoning_effort` string. none, minimal, low,
//     medium, high, xhigh and max are accepted on every model; the levels a
//     model does not list are nulled per entry in overrides.json;
//   - a request field HIPS does not know is answered with 400, and so is a
//     `response_format` on a model that does not list it;
//   - embeddings accept encoding_format and `dimensions`;
//   - transcription takes a multipart form with `file`, `model` and an
//     optional ISO 639 `language`.
package providers

import (
	_ "embed"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

//go:embed assets/hips.svg
var hipsIcon []byte

// HIPSID is the provider identifier stored on model rows.
const HIPSID = "hips"

// HIPSBaseURL is the OpenAI-compatible inference endpoint.
const HIPSBaseURL = "https://ai.hips.com/v1"

func newHIPSProvider() *Definition {
	return &Definition{
		ID:    HIPSID,
		Name:  "HIPS",
		Names: map[string]string{"zh-CN": "HIPS"},
		Description: "deepseek-v4.1-flash, glm-5.4, qwen3.8-27b, qwen3-embedding-8b, " +
			"whisper-large-v3-turbo, etc.",
		Website:      "https://hips.com",
		Icon:         hipsIcon,
		API:          api.APIOpenAICompletions,
		Order:        54,
		RequiresAuth: true,
		Auth:         AuthBearer,
		URLPatterns:  []string{"ai.hips.com"},
		DefaultBaseURLs: map[types.ModelType]string{
			types.ModelTypeKnowledgeQA: HIPSBaseURL,
			types.ModelTypeEmbedding:   HIPSBaseURL,
			types.ModelTypeVLLM:        HIPSBaseURL,
			types.ModelTypeASR:         HIPSBaseURL,
		},
		ModelTypes: []types.ModelType{
			types.ModelTypeKnowledgeQA,
			types.ModelTypeEmbedding,
			types.ModelTypeVLLM,
			types.ModelTypeASR,
		},
		Compat: VendorCompat{
			Embeddings: api.EmbeddingsCompat{
				SendEncodingFormat: api.Ptr(true),
				DimensionsField:    api.Ptr("dimensions"),
			},
			Transcriptions: api.TranscriptionsCompat{
				LanguageParam: api.Ptr(api.LanguageForm),
			},
			OpenAICompletions: api.OpenAICompletionsCompat{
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
