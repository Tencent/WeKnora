// Package providers registers MiniMax's OpenAI-compatible chat endpoint.
//
// Facts (https://platform.minimax.io/docs/api-reference/text-openai-api):
//   - both `max_tokens` (legacy) and `max_completion_tokens` are accepted,
//     and the reference recommends the latter for new integrations, so the
//     protocol default is kept;
//   - thinking is `thinking: {"type": "adaptive"|"disabled"}` (hence
//     thinking_enabled_value "adaptive"). On this OpenAI surface thinking is
//     ON when the field is omitted, so the switch is only sent when the
//     caller asks for one; the M2 generation accepts the field but cannot
//     actually turn thinking off, and models.json marks it "off": null;
//   - prompt caching is automatic and usage reports
//     `prompt_tokens_details.cached_tokens`, hence prompt_cache_accounting
//     (https://platform.minimax.io/docs/api-reference/text-prompt-caching);
//   - the only credential is a bearer API key: the GroupId that the legacy
//     /v1/text/chatcompletion_v2 endpoint required is not used here, so this
//     vendor needs no ExtraFields;
//   - the mainland endpoint is https://api.minimax.cn/v1 and the global one
//     https://api.minimax.io/v1; keys are region-bound (mainland keys to
//     minimax.cn, global keys to minimax.io). Mainland endpoint reference:
//     https://platform.minimax.cn/docs/api-reference/text-openai-api.
//
// Second protocol: an Anthropic Messages facade lives at
// https://api.minimax.io/anthropic (mainland form in MinimaxAnthropicBaseURL), and
// the vendor presents it first for thinking and tool workflows, documented at
// https://platform.minimax.io/docs/api-reference/text-anthropic-api.
// Resolve switches protocol when the base URL ends with /anthropic; this
// package still defaults to the OpenAI-compatible surface, which is the one
// documented for both regions.
//
// unverified: the sampling ranges are contradictory. The OpenAI-surface
// reference gives temperature [0, 2] and top_p [0, 1], but MiniMax rejects
// temperature=0 and top_p=0 in practice with error 2013 ("invalid params,
// param 'top_p' should be in (0,1]"), i.e. the real range is (0, 1]. The
// catalog can only express "no sampling" or "one fixed temperature", not an
// exclusive lower bound, so nothing is configured and zero values still
// reach the vendor;
// unverified: `tool_choice`, `parallel_tool_calls`, `response_format` and
// `prompt_cache_key` are not described on the OpenAI surface, so the
// protocol defaults stand untested;
// MiniMax-M4 uses max_tokens for its 262144-token output cap, replays
// reasoning_content on tool turns, and takes five efforts on both facades.
// See its model-specific catalog overrides.
// unverified for the older models: max output caps. The model table publishes context windows but
// no per-model output cap, so the max_output_tokens in models.json are
// carried over unconfirmed;
// The mainland Anthropic facade is documented at
// https://platform.minimax.cn/docs/api-reference/text-anthropic-api.
package providers

import (
	_ "embed"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

//go:embed assets/minimax.svg
var minimaxIcon []byte

// MinimaxID is the provider identifier stored on model rows.
const MinimaxID = "minimax"

// MinimaxBaseURL is the mainland-China OpenAI-compatible endpoint.
const MinimaxBaseURL = "https://api.minimax.cn/v1"

// MinimaxGlobalBaseURL is the international endpoint.
const MinimaxGlobalBaseURL = "https://api.minimax.io/v1"

// MinimaxAnthropicBaseURL is the Anthropic Messages compatibility facade.
const MinimaxAnthropicBaseURL = "https://api.minimax.cn/anthropic"

func newMinimaxProvider() *Definition {
	return &Definition{
		ID:    MinimaxID,
		Name:  "MiniMax",
		Names: map[string]string{"zh-CN": "MiniMax"},
		Description: "MiniMax-M4, MiniMax-M3, MiniMax-M2.7, etc. Global endpoint " +
			MinimaxGlobalBaseURL + "; Anthropic-compatible facade " + MinimaxAnthropicBaseURL,
		Descriptions: map[string]string{
			"zh-CN": "MiniMax-M4、MiniMax-M3、MiniMax-M2.7 等。国际版 " +
				MinimaxGlobalBaseURL + "；Anthropic 兼容接口 " + MinimaxAnthropicBaseURL,
		},
		Website:      "https://platform.minimax.cn",
		Icon:         minimaxIcon,
		API:          api.APIOpenAICompletions,
		Order:        16,
		RequiresAuth: true,
		Auth:         AuthBearer,
		// Retain inference for saved rows using the previous mainland domain.
		URLPatterns: []string{"minimax.cn", "minimax.io", "minimaxi.com"},
		DefaultBaseURLs: map[types.ModelType]string{
			types.ModelTypeKnowledgeQA: MinimaxBaseURL,
		},
		ModelTypes: []types.ModelType{
			types.ModelTypeKnowledgeQA,
			types.ModelTypeASR,
		},
		Compat: VendorCompat{
			Transcriptions: api.TranscriptionsCompat{
				// https://platform.minimax.io/docs/api-reference/speech-to-text
				// (and the same page on platform.minimax.cn): multipart model
				// (asr-1.0) + file on /v1/speech_to_text rather than the OpenAI
				// path, answering {text, duration, trace_id} for the default
				// json. At most 50 MB and 500 seconds; "超出会返回 400 而不会被截断".
				Path:         api.Ptr("/speech_to_text"),
				MaxFileBytes: api.Ptr(50 << 20),
				// "wav / aiff / flac / alac(m4a) / mp3 / aac / opus / ogg";
				// "不支持无容器的裸 PCM 数据". The language hint is a request
				// header, a BCP-47 tag, not a form field.
				Formats:       []string{"wav", "aiff", "flac", "m4a", "mp3", "aac", "opus", "ogg"},
				LanguageParam: api.Ptr(api.LanguageHeader),
			},
			OpenAICompletions: api.OpenAICompletionsCompat{
				ThinkingFormat:        api.Ptr(api.ThinkingFormatThinkingType),
				ThinkingEnabledValue:  api.Ptr("adaptive"),
				PromptCacheAccounting: api.Ptr(true),
			},
		},
	}
}
