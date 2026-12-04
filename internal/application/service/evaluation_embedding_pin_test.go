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

func retainedEmbeddingRun(t *testing.T, dialect string, template bool) (
	context.Context, *EvaluationService, *evaluationIdentityModels, *runs.Run,
	interfaces.EvaluationRunConfig, *types.KnowledgeBase,
) {
	t.Helper()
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
	config := interfaces.EvaluationRunConfig{Mode: "hybrid", EngineRevision: "synthetic-retained-embedding"}
	kb := &types.KnowledgeBase{ID: "template", TenantID: 1, EmbeddingModelID: "embedding"}
	if template {
		config.KnowledgeBaseID = kb.ID
		svc.knowledgeBaseService = evaluationStartupKB{get: func(id string) (*types.KnowledgeBase, error) {
			require.Equal(t, kb.ID, id)
			return kb, nil
		}}
	}
	require.NoError(t, svc.freezeEvaluationModels(ctx, &config))
	row, err := svc.runStore.Create(ctx, 1, "retained-embedding", config, 1, 2)
	require.NoError(t, err)
	row, err = svc.runStore.Claim(ctx, 1, row.ID)
	require.NoError(t, err)
	item, cached, err := svc.runStore.Begin(ctx, 1, row.ID, row.Owner, 0, `{"question":"synthetic"}`)
	require.NoError(t, err)
	require.False(t, cached)
	require.NoError(t, svc.runStore.Complete(ctx, item, `{"answer":"retained exact result"}`, nil))
	require.NoError(t, svc.runStore.Control(ctx, 1, row.ID, "pause"))
	return ctx, svc, models, row, config, kb
}

func newEmbeddingDefault() *types.Model {
	return &types.Model{
		ID: "new-default-embedding", Name: "new-embedding-selection",
		Type: types.ModelTypeEmbedding, Source: types.ModelSourceRemote, Status: types.ModelStatusActive,
	}
}

func TestEvaluationCenterRetainedEmbeddingPinSurvivesCatalogReorder(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			ctx, svc, models, row, config, _ := retainedEmbeddingRun(t, dialect, false)
			before, err := svc.runStore.Items(ctx, 1, row.ID)
			require.NoError(t, err)
			models.models = append([]*types.Model{newEmbeddingDefault()}, models.models...)
			view, err := svc.ControlEvaluationRun(ctx, row.ID, "resume", config.EngineRevision)
			require.NoError(t, err, "catalog reorder must not replace the retained embedding selection")
			require.Equal(t, "embedding", view.Config.EmbeddingModelID)
			require.Equal(t, config.ModelConfigHash, view.Config.ModelConfigHash)
			require.Equal(t, "run", view.Control)
			require.Equal(t, 1, view.StepsStarted)
			after, err := svc.runStore.Items(ctx, 1, row.ID)
			require.NoError(t, err)
			require.Equal(t, before, after, "resume must retain exact receipts without invoking a pipeline")
		})
	}
}

func TestEvaluationCenterFreshRunsIgnoreCallerEmbeddingPin(t *testing.T) {
	svc, models := newEvaluationIdentityFixture()
	models.models = append([]*types.Model{newEmbeddingDefault()}, models.models...)
	config := interfaces.EvaluationRunConfig{Mode: "hybrid", EmbeddingModelID: "caller-supplied"}
	require.NoError(t, svc.freezeEvaluationModels(t.Context(), &config))
	require.Equal(t, "new-default-embedding", config.EmbeddingModelID)
}

func TestEvaluationCenterRetainedEmbeddingPinKeepsExistingGuards(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			for _, change := range []string{"model changed", "model missing", "template changed", "foreign template"} {
				t.Run(change, func(t *testing.T) {
					withTemplate := change == "template changed" || change == "foreign template"
					ctx, svc, models, row, config, kb := retainedEmbeddingRun(t, dialect, withTemplate)
					before, err := svc.runStore.Items(ctx, 1, row.ID)
					require.NoError(t, err)
					switch change {
					case "model changed":
						models.models[0].Name = "changed-existing-model"
					case "model missing":
						models.models = models.models[1:]
					case "template changed":
						models.models = append(models.models, newEmbeddingDefault())
						kb.EmbeddingModelID = "new-default-embedding"
					case "foreign template":
						kb.TenantID = 2
					}
					view, err := svc.ControlEvaluationRun(ctx, row.ID, "resume", config.EngineRevision)
					require.Error(t, err, "retaining a pin must not bypass current model/template authority")
					require.Nil(t, view)
					retained, err := svc.runStore.Get(ctx, 1, row.ID)
					require.NoError(t, err)
					require.Equal(t, "pause", retained.Control)
					require.Equal(t, config.ModelConfigHash, evaluationRunView(retained).Config.ModelConfigHash)
					after, err := svc.runStore.Items(ctx, 1, row.ID)
					require.NoError(t, err)
					require.Equal(t, before, after)
				})
			}
		})
	}
}
