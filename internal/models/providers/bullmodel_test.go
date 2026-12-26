package providers_test

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/api/openaicompletions"
	"github.com/Tencent/WeKnora/internal/models/providers"
	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBullModelProvider(t *testing.T) {
	v, ok := modelruntime.Get("bullmodel")
	require.True(t, ok)
	for _, mt := range []types.ModelType{types.ModelTypeKnowledgeQA, types.ModelTypeEmbedding} {
		assert.Equal(t, "https://api.bullmodel.com/v1", v.GetDefaultURL(mt), mt)
	}
	assert.Equal(t, "bullmodel", modelruntime.DetectByURL("https://api.bullmodel.com/v1"))
	assert.Error(t, v.ValidateConfig(&providers.Config{ModelName: "gpt-5"}))
	assert.NoError(t, v.ValidateConfig(&providers.Config{ModelName: "gpt-5", APIKey: "k"}))

	r, err := modelruntime.Resolve(modelruntime.Ref{
		Provider: "bullmodel", Model: "gpt-5", ModelType: types.ModelTypeKnowledgeQA,
	})
	require.NoError(t, err)
	assert.Equal(t, "https://api.bullmodel.com/v1", r.BaseURL)
	assert.Equal(t, api.APIOpenAICompletions, r.API)
}

func TestBullModelCompat(t *testing.T) {
	unknown := resolve(t, "bullmodel", "claude-sonnet-4-6")
	assert.Equal(t, api.ThinkingFormatOpenAI, unknown.OpenAICompletions.ThinkingFormat)
	assert.True(t, unknown.OpenAICompletions.SupportsReasoningEffort)
	assert.Equal(t, "max_tokens", unknown.OpenAICompletions.MaxTokensField)
	assert.True(t, unknown.OpenAICompletions.SupportsTemperature)
	assert.Equal(t, "none", unknown.ThinkingLevels.Value(api.ReasoningOff))
	assert.Equal(t, "xhigh", unknown.ThinkingLevels.Value(api.ReasoningXHigh))
	assert.Equal(t, "max", unknown.ThinkingLevels.Value(api.ReasoningMax))

	gpt5 := resolve(t, "bullmodel", "gpt-5")
	assert.True(t, gpt5.Cataloged)
	assert.True(t, gpt5.Spec.Reasoning)
	assert.Equal(t, api.ThinkingFormatOpenAI, gpt5.OpenAICompletions.ThinkingFormat)
	assert.True(t, gpt5.OpenAICompletions.SupportsReasoningEffort)
	assert.False(t, gpt5.OpenAICompletions.SupportsTemperature)
	assert.Equal(t, "max_completion_tokens", gpt5.OpenAICompletions.MaxTokensField)
	assert.False(t, gpt5.ThinkingLevels.Supports(api.ReasoningOff))
	assert.Equal(t, "high", gpt5.ThinkingLevels.Value(api.ReasoningXHigh))
	assert.Equal(t, "high", gpt5.ThinkingLevels.Value(api.ReasoningMax))

	for _, model := range []string{"gpt-5", "gpt-5-mini", "gpt-5-nano"} {
		r := resolve(t, "bullmodel", model)
		assert.True(t, r.Cataloged, model)
		assert.True(t, r.Spec.Reasoning, model)
		assert.False(t, r.OpenAICompletions.SupportsTemperature, model)
		assert.False(t, r.ThinkingLevels.Supports(api.ReasoningOff), model)
		assert.Equal(t, "high", r.ThinkingLevels.Value(api.ReasoningXHigh), model)
		assert.Equal(t, "high", r.ThinkingLevels.Value(api.ReasoningMax), model)
	}
	gpt51 := resolve(t, "bullmodel", "gpt-5.1")
	assert.True(t, gpt51.ThinkingLevels.Supports(api.ReasoningOff))
	assert.Equal(t, "none", gpt51.ThinkingLevels.Value(api.ReasoningOff))

	c := openaicompletions.New(openaicompletions.Config{
		Endpoint:       api.Endpoint{Model: gpt5.RemoteModel},
		Settings:       gpt5.OpenAICompletions,
		ThinkingLevels: gpt5.ThinkingLevels,
		Reasoning:      gpt5.Spec.Reasoning,
	})
	body, err := c.BuildRequestBody(
		[]api.Message{{Role: "user", Content: "hi"}},
		&api.Options{MaxTokens: 128, Temperature: 0.3, ReasoningEffort: api.ReasoningHigh},
		false,
	)
	require.NoError(t, err)
	assert.NotContains(t, body, "temperature")
	assert.Equal(t, "high", body["reasoning_effort"])
	assert.Equal(t, 128, body["max_completion_tokens"])

	for _, model := range []string{"o1", "o3-mini", "o4-mini"} {
		r := resolve(t, "bullmodel", model)
		assert.True(t, r.Cataloged, model)
		assert.True(t, r.Spec.Reasoning, model)
		assert.False(t, r.OpenAICompletions.SupportsTemperature, model)
		assert.False(t, r.ThinkingLevels.Supports(api.ReasoningOff), model)
		assert.Equal(t, "low", r.ThinkingLevels.Value(api.ReasoningMinimal), model)
		assert.Equal(t, "high", r.ThinkingLevels.Value(api.ReasoningXHigh), model)
		assert.Equal(t, "high", r.ThinkingLevels.Value(api.ReasoningMax), model)
	}

	embedding, err := modelruntime.Resolve(modelruntime.Ref{
		Provider: "bullmodel", Model: "text-embedding-3-large", ModelType: types.ModelTypeEmbedding,
	})
	require.NoError(t, err)
	assert.True(t, embedding.Embeddings.SendEncodingFormat)
	assert.Equal(t, "dimensions", embedding.Embeddings.DimensionsField)
}
