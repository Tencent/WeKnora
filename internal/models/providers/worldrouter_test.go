package providers_test

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/models/providers"
	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWorldRouterCatalog(t *testing.T) {
	v, ok := modelruntime.Get(providers.WorldRouterID)
	require.True(t, ok)
	assert.Equal(t, providers.WorldRouterBaseURL, v.GetDefaultURL(types.ModelTypeKnowledgeQA))
	assert.Equal(t, providers.WorldRouterID, modelruntime.DetectByURL(providers.WorldRouterBaseURL))
	assert.Error(t, v.ValidateConfig(&providers.Config{ModelName: "claude-sonnet-5-5"}))
	assert.NoError(t, v.ValidateConfig(&providers.Config{ModelName: "claude-sonnet-5-5", APIKey: "test-key"}))

	for _, model := range []string{"claude-sonnet-5-5", "deepseek-v4-flash"} {
		r, err := modelruntime.Resolve(modelruntime.Ref{
			Provider: providers.WorldRouterID, Model: model, ModelType: types.ModelTypeKnowledgeQA,
		})
		require.NoError(t, err, model)
		assert.True(t, r.Cataloged, model)
	}
}
