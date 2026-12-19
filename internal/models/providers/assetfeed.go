// Package providers registers AssetFeed's OpenAI-compatible embedding and
// Cohere-compatible rerank endpoints.
package providers

import (
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

// AssetFeedID is the provider identifier stored on model rows.
const AssetFeedID = "assetfeed"

// AssetFeedBaseURL serves both embedding and rerank APIs.
const AssetFeedBaseURL = "https://api.assetfeed.com/api/v1/models"

func newAssetFeedProvider() *Definition {
	return &Definition{
		ID:           AssetFeedID,
		Name:         "AssetFeed",
		Names:        map[string]string{"zh-CN": "AssetFeed"},
		Description:  "AssetFeed embedding and reranking models",
		Descriptions: map[string]string{"zh-CN": "AssetFeed 向量与重排模型"},
		Website:      "https://assetfeed.com",
		Icon:         genericIcon,
		API:          api.APIOpenAICompletions,
		RerankAPI:    api.RerankCohere,
		Order:        58,
		RequiresAuth: true,
		Auth:         AuthBearer,
		URLPatterns:  []string{"api.assetfeed.com"},
		DefaultBaseURLs: map[types.ModelType]string{
			types.ModelTypeEmbedding: AssetFeedBaseURL,
			types.ModelTypeRerank:    AssetFeedBaseURL,
		},
		ModelTypes: []types.ModelType{types.ModelTypeEmbedding, types.ModelTypeRerank},
		Compat: VendorCompat{
			Embeddings: api.EmbeddingsCompat{
				SendEncodingFormat: api.Ptr(true),
				DimensionsField:    api.Ptr("dimensions"),
				InputTypeField:     api.Ptr("input_type"),
				InputTypeValues: map[string]string{
					"document": "document",
					"query":    "query",
				},
				MaxBatchSize: api.Ptr(64),
			},
			Rerank: api.RerankCompat{
				SendTopN:     api.Ptr(true),
				MaxDocuments: api.Ptr(100),
			},
		},
	}
}
