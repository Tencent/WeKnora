package providers

import (
	_ "embed"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
)

//go:embed assets/worldrouter.svg
var worldrouterIcon []byte

// WorldRouterID is the provider identifier stored on model rows.
const WorldRouterID = "worldrouter"

// WorldRouterBaseURL is the OpenAI-compatible inference endpoint.
const WorldRouterBaseURL = "https://inference-api.worldrouter.ai/v1"

func newWorldRouterProvider() *Definition {
	return &Definition{
		ID:           WorldRouterID,
		Name:         "WorldRouter",
		Description:  "Claude Sonnet 5.5, DeepSeek V4 Flash, and other chat models",
		Website:      "https://www.worldrouter.ai",
		Icon:         worldrouterIcon,
		API:          api.APIOpenAICompletions,
		Order:        54,
		RequiresAuth: true,
		Auth:         AuthBearer,
		URLPatterns:  []string{"inference-api.worldrouter.ai"},
		DefaultBaseURLs: map[types.ModelType]string{
			types.ModelTypeKnowledgeQA: WorldRouterBaseURL,
		},
		ModelTypes: []types.ModelType{types.ModelTypeKnowledgeQA},
	}
}
