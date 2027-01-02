package providers_test

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/providers"
	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHIPSCatalog(t *testing.T) {
	v, ok := modelruntime.Get(providers.HIPSID)
	require.True(t, ok)
	for _, mt := range []types.ModelType{
		types.ModelTypeKnowledgeQA, types.ModelTypeEmbedding, types.ModelTypeVLLM, types.ModelTypeASR,
	} {
		assert.Equal(t, "https://ai.hips.com/v1", v.GetDefaultURL(mt), mt)
	}
	assert.Equal(t, "hips", modelruntime.DetectByURL("https://ai.hips.com/v1"))
	assert.Error(t, v.ValidateConfig(&providers.Config{ModelName: "deepseek-v4.1-flash"}))
	assert.NoError(t, v.ValidateConfig(&providers.Config{ModelName: "deepseek-v4.1-flash", APIKey: "k"}))

	resolve := func(model string, mt types.ModelType) *modelruntime.Resolved {
		r, err := modelruntime.Resolve(modelruntime.Ref{Provider: "hips", Model: model, ModelType: mt})
		require.NoError(t, err, model)
		assert.True(t, r.Cataloged, model)
		return r
	}

	chat := resolve("deepseek-v4.1-flash", types.ModelTypeKnowledgeQA)
	assert.Equal(t, "max_completion_tokens", chat.OpenAICompletions.MaxTokensField)
	assert.True(t, chat.OpenAICompletions.SupportsReasoningEffort)
	assert.True(t, chat.OpenAICompletions.SupportsResponseFormat)
	assert.False(t, chat.OpenAICompletions.SupportsStore)
	assert.Equal(t, "none", chat.ThinkingLevels.Value(api.ReasoningOff))
	assert.True(t, chat.ThinkingLevels.Supports(api.ReasoningMax))
	assert.False(t, chat.ThinkingLevels.Supports(api.ReasoningMedium))

	// Reasoning on this model cannot be switched off, so "off" is not offered.
	assert.False(t, resolve("gpt-oss-120b", types.ModelTypeKnowledgeQA).ThinkingLevels.Supports(api.ReasoningOff))

	// HIPS answers 400 to response_format on a model that does not list it.
	assert.False(t, resolve("qwen3.6-35b-a3b", types.ModelTypeKnowledgeQA).OpenAICompletions.SupportsResponseFormat)

	embedding := resolve("qwen3-embedding-8b", types.ModelTypeEmbedding)
	assert.True(t, embedding.Embeddings.SendEncodingFormat)
	assert.Equal(t, "dimensions", embedding.Embeddings.DimensionsField)

	asr := resolve("whisper-large-v3-turbo", types.ModelTypeASR)
	assert.Equal(t, api.LanguageForm, asr.Transcriptions.LanguageParam)
	assert.Empty(t, asr.Transcriptions.ResponseFormat)
}
