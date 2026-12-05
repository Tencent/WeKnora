package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type evaluationDefaultsCatalog struct {
	interfaces.ModelService
	models []*types.Model
}

func (c *evaluationDefaultsCatalog) ListModels(context.Context) ([]*types.Model, error) {
	return c.models, nil
}

func (c *evaluationDefaultsCatalog) GetModelByID(_ context.Context, id string) (*types.Model, error) {
	for _, model := range c.models {
		if model != nil && model.ID == id {
			return model, nil
		}
	}
	return nil, nil
}

func TestEvaluationModelDefaultsContract(t *testing.T) {
	roles := []types.ModelType{types.ModelTypeEmbedding, types.ModelTypeKnowledgeQA, types.ModelTypeRerank}
	cases := []string{
		"workspace_purpose", "deployment_default", "skip_inactive", "unavailable",
		"explicit_wrong_type", "explicit_inactive", "explicit_pin",
	}
	for _, role := range roles {
		for _, kind := range cases {
			t.Run(string(role)+"/"+kind, func(t *testing.T) {
				catalog := &evaluationDefaultsCatalog{}
				for _, current := range roles {
					catalog.models = append(catalog.models, &types.Model{
						ID: string(current), Name: string(current), Type: current, Status: types.ModelStatusActive,
					})
				}
				var first *types.Model
				for _, model := range catalog.models {
					if model.Type == role {
						first = model
					}
				}
				require.NotNil(t, first)
				preferred := &types.Model{
					ID: "preferred-" + string(role), Name: "preferred", Type: role, Status: types.ModelStatusActive,
				}
				catalog.models = append(catalog.models, nil, preferred)
				config := interfaces.EvaluationRunConfig{Mode: "rerank"}
				pin, expectedID, wantError := "", preferred.ID, false
				switch kind {
				case "workspace_purpose":
					preferred.DefaultFor = []string{string(role)}
				case "deployment_default":
					preferred.IsDefault = true
				case "skip_inactive":
					first.Status = types.ModelStatusDownloading
				case "unavailable":
					first.Status = types.ModelStatusDownloading
					preferred.Status = types.ModelStatusDownloadFailed
					wantError = role != types.ModelTypeKnowledgeQA
				case "explicit_wrong_type", "explicit_inactive", "explicit_pin":
					if kind == "explicit_wrong_type" {
						preferred.Type = types.ModelTypeASR
						wantError = true
					}
					if kind == "explicit_inactive" {
						preferred.Status = types.ModelStatusDownloading
						wantError = true
					}
					switch role {
					case types.ModelTypeEmbedding:
						pin = preferred.ID // Only the retained server-owned selection supplies this argument.
					case types.ModelTypeKnowledgeQA:
						config.ChatModelID = preferred.ID
					case types.ModelTypeRerank:
						config.RerankModelID = preferred.ID
					}
				}
				svc := &EvaluationService{modelService: catalog}
				err := svc.freezeEvaluationModelSelection(t.Context(), &config, pin)
				if wantError {
					require.Error(t, err, "reject unusable selections before indexing or model execution")
					return
				}
				require.NoError(t, err)
				actual := map[types.ModelType]string{
					types.ModelTypeEmbedding:   config.EmbeddingModelID,
					types.ModelTypeKnowledgeQA: config.ChatModelID,
					types.ModelTypeRerank:      config.RerankModelID,
				}
				if role == types.ModelTypeKnowledgeQA && kind == "unavailable" {
					expectedID = "" // Retrieval-only rerank does not invoke an answer model.
				}
				require.Equal(t, expectedID, actual[role])
				require.NotEmpty(t, config.ModelConfigHash)
			})
		}
	}
}
