package service

import (
	"context"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type evaluationIdentityModels struct {
	interfaces.ModelService
	models []*types.Model
}

func (s *evaluationIdentityModels) ListModels(context.Context) ([]*types.Model, error) {
	return s.models, nil
}

func (s *evaluationIdentityModels) GetModelByID(_ context.Context, id string) (*types.Model, error) {
	for _, model := range s.models {
		if model.ID == id {
			return model, nil
		}
	}
	return nil, nil
}

func newEvaluationIdentityFixture() (*EvaluationService, *evaluationIdentityModels) {
	models := &evaluationIdentityModels{models: []*types.Model{
		{
			ID: "embedding", Name: "embedding-original", Type: types.ModelTypeEmbedding,
			Source: types.ModelSourceRemote, Status: types.ModelStatusActive,
		},
		{
			ID: "chat", Name: "chat-original", Type: types.ModelTypeKnowledgeQA,
			Source: types.ModelSourceRemote, Status: types.ModelStatusActive,
		},
		{
			ID: "rerank", Name: "rerank-original", Type: types.ModelTypeRerank,
			Source: types.ModelSourceRemote, Status: types.ModelStatusActive,
		},
	}}
	return &EvaluationService{modelService: models}, models
}

// These tests use unchanged public contracts so the exact same assertions can
// run on the pre-fix source. No provider, corpus import or background job starts.
func TestEvaluationCenterModelIdentityTracksRuntimeSelection(t *testing.T) {
	for _, role := range []int{0, 1, 2} {
		for _, field := range []string{"name", "source"} {
			t.Run([]string{"embedding", "chat", "rerank"}[role]+"/"+field, func(t *testing.T) {
				svc, models := newEvaluationIdentityFixture()
				config := interfaces.EvaluationRunConfig{Mode: "rerank"}
				require.NoError(t, svc.freezeEvaluationModels(t.Context(), &config))
				original := config.ModelConfigHash
				if field == "name" {
					models.models[role].Name = "changed-provider-model"
				} else {
					models.models[role].Source = types.ModelSourceLocal
				}
				require.NoError(t, svc.freezeEvaluationModels(t.Context(), &config))
				require.NotEqual(t, original, config.ModelConfigHash,
					"runtime model name and source must invalidate evaluation identity")
			})
		}
	}
	t.Run("display metadata remains comparable", func(t *testing.T) {
		svc, models := newEvaluationIdentityFixture()
		config := interfaces.EvaluationRunConfig{Mode: "rerank"}
		require.NoError(t, svc.freezeEvaluationModels(t.Context(), &config))
		original := config.ModelConfigHash
		models.models[1].DisplayName = "New friendly label"
		models.models[1].Description = "New documentation"
		require.NoError(t, svc.freezeEvaluationModels(t.Context(), &config))
		require.Equal(t, original, config.ModelConfigHash)
	})
}

func TestEvaluationCenterModelIdentityFencesRetainedResume(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		for _, field := range []string{"name", "source"} {
			t.Run(dialect+"/"+field, func(t *testing.T) {
				db := syncdb.Open(t, dialect)
				directory := "sqlite"
				if dialect == "postgres" {
					directory = "versioned"
				}
				raw, err := os.ReadFile("../../../migrations/" + directory + "/003057_evaluation_runs.up.sql")
				require.NoError(t, err)
				require.NoError(t, db.Exec(string(raw)).Error)
				svc, models := newEvaluationIdentityFixture()
				svc.runStore = runs.New(db)
				ctx := types.WithExecutionTenant(t.Context(), 1)
				config := interfaces.EvaluationRunConfig{Mode: "rerank", EngineRevision: "synthetic-identity-revision"}
				require.NoError(t, svc.freezeEvaluationModels(ctx, &config))
				row, err := svc.runStore.Create(ctx, 1, "retained-identity", config, 1, 2)
				require.NoError(t, err)
				row, err = svc.runStore.Claim(ctx, 1, row.ID)
				require.NoError(t, err)
				item, cached, err := svc.runStore.Begin(ctx, 1, row.ID, row.Owner, 0, `{"question":"synthetic"}`)
				require.NoError(t, err)
				require.False(t, cached)
				require.NoError(t, svc.runStore.Complete(ctx, item, `{"answer":"retained exact outcome"}`, nil))
				require.NoError(t, svc.runStore.Control(ctx, 1, row.ID, "pause"))
				before, err := svc.runStore.Items(ctx, 1, row.ID)
				require.NoError(t, err)
				original := *models.models[1]
				if field == "name" {
					models.models[1].Name = "changed-provider-model"
				} else {
					models.models[1].Source = types.ModelSourceLocal
				}
				view, err := svc.ControlEvaluationRun(ctx, row.ID, "resume", config.EngineRevision)
				require.ErrorContains(t, err, "model configuration changed",
					"changed runtime selection must not resume retained evaluation")
				require.Nil(t, view)
				retained, err := svc.runStore.Get(ctx, 1, row.ID)
				require.NoError(t, err)
				require.Equal(t, "pause", retained.Control)
				require.Equal(t, config.ModelConfigHash, evaluationRunView(retained).Config.ModelConfigHash)
				*models.models[1] = original
				view, err = svc.ControlEvaluationRun(ctx, row.ID, "resume", config.EngineRevision)
				require.NoError(t, err)
				require.Equal(t, "run", view.Control)
				require.Equal(t, 1, view.StepsStarted)
				after, err := svc.runStore.Items(ctx, 1, row.ID)
				require.NoError(t, err)
				require.Equal(t, before, after, "identity rejection/restoration must retain exact receipts")
			})
		}
	}
}
