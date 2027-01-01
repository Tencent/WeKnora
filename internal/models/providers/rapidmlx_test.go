package providers_test

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/models/providers"
	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRapidMLXCatalog(t *testing.T) {
	v, ok := modelruntime.Get("rapidmlx")
	require.True(t, ok)
	assert.Equal(t, "Rapid-MLX", v.Name)
	assert.Empty(t, v.Models())
	assert.False(t, v.RequiresAuth)
	assert.Equal(t, providers.AuthBearer, v.Auth)
	assert.Empty(t, v.ExtraFields)

	const baseURL = "http://127.0.0.1:8000/v1"
	modelTypes := []types.ModelType{
		types.ModelTypeKnowledgeQA, types.ModelTypeEmbedding, types.ModelTypeRerank, types.ModelTypeVLLM,
	}
	assert.ElementsMatch(t, modelTypes, v.ModelTypes)
	for _, mt := range modelTypes {
		assert.Equal(t, baseURL, v.GetDefaultURL(mt), mt)
	}
	for _, url := range []string{"http://rapid-mlx.internal/v1", "http://rapidmlx.internal/v1"} {
		assert.Equal(t, "rapidmlx", modelruntime.DetectByURL(url), url)
	}
	// Other local servers (vLLM, SGLang, ...) commonly listen on port 8000 too,
	// so the address alone must not reclassify an existing generic row.
	for _, url := range []string{baseURL, "http://localhost:8000/v1", "http://another-server:8000/v1"} {
		assert.Equal(t, providers.GenericID, modelruntime.DetectByURL(url), url)
	}

	assert.NoError(t, v.ValidateConfig(&providers.Config{BaseURL: baseURL, ModelName: "local-model"}))
	assert.ErrorContains(t, v.ValidateConfig(&providers.Config{ModelName: "local-model"}), "base URL is required")
	assert.ErrorContains(t, v.ValidateConfig(&providers.Config{BaseURL: baseURL}), "model name is required")
}
