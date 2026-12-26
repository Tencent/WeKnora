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

func TestHopscotchCatalog(t *testing.T) {
	v, ok := modelruntime.Get("hopscotch")
	require.True(t, ok)
	assert.Equal(t, []types.ModelType{types.ModelTypeKnowledgeQA}, v.ModelTypes)
	assert.Equal(t, "https://api.hopscotchlabs.ai/v1", v.GetDefaultURL(types.ModelTypeKnowledgeQA))
	assert.Equal(t, "hopscotch", modelruntime.DetectByURL("https://api.hopscotchlabs.ai/v1"))
	assert.Error(t, v.ValidateConfig(&providers.Config{ModelName: "z-ai/glm-5.3"}))
	assert.NoError(t, v.ValidateConfig(&providers.Config{ModelName: "z-ai/glm-5.3", APIKey: "k"}))

	r, err := modelruntime.Resolve(modelruntime.Ref{
		Provider: "hopscotch", Model: "z-ai/glm-5.3", ModelType: types.ModelTypeKnowledgeQA,
	})
	require.NoError(t, err)
	assert.True(t, r.Cataloged)
	assert.Equal(t, "max_tokens", r.OpenAICompletions.MaxTokensField)
	assert.True(t, r.OpenAICompletions.SupportsReasoningEffort)
	// GLM-5.3 has no off switch on Hopscotch (thinking disabled is a 400) and
	// accepts reasoning_effort low, high and max only.
	assert.False(t, r.ThinkingLevels.Supports(api.ReasoningOff))
	assert.Equal(t, "low", r.ThinkingLevels.Value(api.ReasoningMinimal))
	assert.Equal(t, "high", r.ThinkingLevels.Value(api.ReasoningMedium))
	assert.Equal(t, "max", r.ThinkingLevels.Value(api.ReasoningXHigh))
	assert.Equal(t, "max", r.ThinkingLevels.Value(api.ReasoningMax))
}
