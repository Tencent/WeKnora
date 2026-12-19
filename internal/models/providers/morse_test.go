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

func TestMorseCatalog(t *testing.T) {
	v, ok := modelruntime.Get("morse")
	require.True(t, ok)
	for _, mt := range []types.ModelType{types.ModelTypeKnowledgeQA, types.ModelTypeVLLM} {
		assert.Equal(t, "https://inference.trymorse.ai/v1", v.GetDefaultURL(mt), mt)
	}
	assert.Equal(t, "morse", modelruntime.DetectByURL("https://inference.trymorse.ai/v1"))
	assert.Error(t, v.ValidateConfig(&providers.Config{ModelName: "z-ai/glm-5.3-uncensored"}))
	assert.NoError(t, v.ValidateConfig(&providers.Config{ModelName: "z-ai/glm-5.3-uncensored", APIKey: "k"}))

	resolve := func(model string) *modelruntime.Resolved {
		r, err := modelruntime.Resolve(modelruntime.Ref{
			Provider: "morse", Model: model, ModelType: types.ModelTypeKnowledgeQA,
		})
		require.NoError(t, err, model)
		assert.True(t, r.Cataloged, model)
		return r
	}

	// none, low, high and max.
	for _, model := range []string{
		"deepseek-ai/deepseek-v4.1-flash-uncensored", "moonshotai/kimi-k3.1-pro-uncensored",
	} {
		r := resolve(model)
		assert.Equal(t, "max_tokens", r.OpenAICompletions.MaxTokensField, model)
		assert.True(t, r.OpenAICompletions.SupportsReasoningEffort, model)
		assert.Equal(t, "none", r.ThinkingLevels.Value(api.ReasoningOff), model)
		assert.Equal(t, "high", r.ThinkingLevels.Value(api.ReasoningMedium), model)
		assert.Equal(t, "max", r.ThinkingLevels.Value(api.ReasoningMax), model)
	}

	// low, high and max: reasoning cannot be switched off.
	for _, model := range []string{"z-ai/glm-5.3-uncensored", "z-ai/glm-5.3-flash-uncensored"} {
		r := resolve(model)
		assert.False(t, r.ThinkingLevels.Supports(api.ReasoningOff), model)
		assert.Equal(t, "low", r.ThinkingLevels.Value(api.ReasoningLow), model)
		assert.True(t, r.ThinkingLevels.Supports(api.ReasoningMax), model)
	}

	// none and high.
	r := resolve("xiaomi/mimo-v2.6-flash-uncensored")
	assert.Equal(t, "none", r.ThinkingLevels.Value(api.ReasoningOff))
	assert.Equal(t, "high", r.ThinkingLevels.Value(api.ReasoningLow))
	assert.False(t, r.ThinkingLevels.Supports(api.ReasoningMax))

	// high only.
	r = resolve("google/gemma-4-26b-a4b-uncensored")
	assert.False(t, r.ThinkingLevels.Supports(api.ReasoningOff))
	assert.Equal(t, "high", r.ThinkingLevels.Value(api.ReasoningMinimal))
	assert.False(t, r.ThinkingLevels.Supports(api.ReasoningMax))

	// Always reasons and takes no reasoning_effort.
	r = resolve("tencent/hy4-uncensored")
	assert.False(t, r.OpenAICompletions.SupportsReasoningEffort)
	assert.False(t, r.ThinkingLevels.Supports(api.ReasoningOff))
}
