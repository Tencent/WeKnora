package service

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

func TestEvaluationRetrievalAdmissionWithoutChatModel(t *testing.T) {
	for _, mode := range []string{"bm25", "vector", "hybrid", "rerank", "rag"} {
		t.Run(mode, func(t *testing.T) {
			catalog := &evaluationDefaultsCatalog{models: []*types.Model{
				{ID: "embedding", Type: types.ModelTypeEmbedding, Status: types.ModelStatusActive},
				{ID: "rerank", Type: types.ModelTypeRerank, Status: types.ModelStatusActive},
			}}
			svc := &EvaluationService{modelService: catalog}
			config := interfaces.EvaluationRunConfig{Mode: mode}
			err := svc.freezeEvaluationModels(t.Context(), &config)
			if mode == "rag" {
				require.Error(t, err, "answer generation still requires a real chat model")
				return
			}
			require.NoError(t, err, "retrieval-only admission must not require an unused chat model")
			require.Equal(t, "embedding", config.EmbeddingModelID)
			require.Empty(t, config.ChatModelID, "do not invent a model or silently enable generation")
			require.NotEmpty(t, config.ModelConfigHash)
		})
	}
}

func TestEvaluationRetrievalTemplateSetupWithoutChatModel(t *testing.T) {
	db := syncdb.Open(t, "sqlite")
	raw, err := os.ReadFile("../../../migrations/sqlite/003057_evaluation_runs.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(raw)).Error)
	ctx, cancel := context.WithCancel(types.WithExecutionTenant(t.Context(), 7))
	defer cancel()
	store := runs.New(db)
	row, err := store.Create(ctx, 7, "no-chat-template", map[string]string{"mode": "bm25"}, 1, 2)
	require.NoError(t, err)
	row, err = store.Claim(ctx, 7, row.ID)
	require.NoError(t, err)
	ctx = context.WithValue(ctx, evaluationRunKey{}, &evaluationRunBinding{
		row: row, stop: cancel,
		config: interfaces.EvaluationRunConfig{Mode: "bm25", EmbeddingModelID: "embedding", TopK: 5},
	})
	deleted := make(chan string, 1)
	svc := &EvaluationService{
		config: &config.Config{Conversation: &config.ConversationConfig{Summary: &config.SummaryConfig{}}},
		modelService: &evaluationDefaultsCatalog{models: []*types.Model{
			{ID: "embedding", Type: types.ModelTypeEmbedding, Status: types.ModelStatusActive},
		}},
		knowledgeBaseService: evaluationStartupKB{
			get: func(id string) (*types.KnowledgeBase, error) {
				require.Equal(t, "source-kb", id)
				return &types.KnowledgeBase{ID: id, TenantID: 7, EmbeddingModelID: "embedding"}, nil
			},
			create: func(kb *types.KnowledgeBase) (*types.KnowledgeBase, error) {
				require.Empty(t, kb.SummaryModelID)
				kb.ID, kb.TenantID = "temporary-kb", 7
				return kb, nil
			},
			remove: func(_ context.Context, id string) error {
				deleted <- id
				return nil
			},
		},
		// Stop in the worker before corpus indexing or any provider invocation.
		dataset:                 evaluationCleanupDataset{err: errors.New("controlled dataset stop")},
		runStore:                store,
		evaluationMemoryStorage: newEvaluationMemoryStorage(),
	}
	_, err = svc.Evaluation(ctx, "fixture", "source-kb", "", "")
	require.NoError(t, err, "retrieval template setup must not require the late chat fallback")
	select {
	case id := <-deleted:
		require.Equal(t, "temporary-kb", id)
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not preserve isolated cleanup ownership")
	}
	require.Eventually(t, func() bool {
		retained, getErr := store.Get(context.WithoutCancel(ctx), 7, row.ID)
		return getErr == nil && retained.State == "failed"
	}, 5*time.Second, time.Millisecond)
}

type retrievalEvaluationKBSetup struct {
	interfaces.KnowledgeBaseService
	input *types.KnowledgeBase
	err   error
}

func (s *retrievalEvaluationKBSetup) CreateKnowledgeBase(
	_ context.Context, kb *types.KnowledgeBase,
) (*types.KnowledgeBase, error) {
	s.input = kb
	return nil, s.err
}

func TestEvaluationRetrievalSetupWithoutChatModel(t *testing.T) {
	for _, mode := range []string{"bm25", "vector", "hybrid", "rerank", "rag", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			ctx := types.WithExecutionTenant(t.Context(), 1)
			if mode != "legacy" {
				binding := &evaluationRunBinding{config: interfaces.EvaluationRunConfig{
					Mode: mode, EmbeddingModelID: "embedding",
				}}
				ctx = context.WithValue(ctx, evaluationRunKey{}, binding)
			}
			stop := errors.New("controlled stop at isolated knowledge-base creation")
			kb := &retrievalEvaluationKBSetup{err: stop}
			svc := &EvaluationService{
				modelService: &evaluationDefaultsCatalog{models: []*types.Model{
					{
						ID: "embedding", Type: types.ModelTypeEmbedding,
						Status: types.ModelStatusActive,
					},
				}},
				knowledgeBaseService: kb,
			}
			_, err := svc.Evaluation(ctx, "fixture", "", "", "")
			if mode == "rag" || mode == "legacy" {
				require.Error(t, err)
				require.Nil(t, kb.input, "generation paths reject before creating any isolated data")
				return
			}
			require.ErrorIs(t, err, stop,
				"retrieval setup must reach isolated creation without a chat model")
			require.NotNil(t, kb.input)
			require.Equal(t, "embedding", kb.input.EmbeddingModelID)
			require.Empty(t, kb.input.SummaryModelID)
			require.Equal(t, mode != "bm25", kb.input.IndexingStrategy.VectorEnabled)
			require.Equal(t, mode != "vector", kb.input.IndexingStrategy.KeywordEnabled)
			require.False(t, kb.input.AutoTagConfig.Enabled)
			require.False(t, kb.input.QuestionGenerationConfig.Enabled)
		})
	}
}
