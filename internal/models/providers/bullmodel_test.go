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
