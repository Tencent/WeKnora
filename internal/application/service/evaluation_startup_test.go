package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type evaluationStartupModels struct {
	interfaces.ModelService
	list func() ([]*types.Model, error)
}

func (s evaluationStartupModels) ListModels(context.Context) ([]*types.Model, error) {
	return s.list()
}

type evaluationStartupKB struct {
	interfaces.KnowledgeBaseService
	get    func(string) (*types.KnowledgeBase, error)
	create func(*types.KnowledgeBase) (*types.KnowledgeBase, error)
	remove func(context.Context, string) error
}

func (s evaluationStartupKB) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	return s.get(id)
}

func (s evaluationStartupKB) CreateKnowledgeBase(
	_ context.Context, kb *types.KnowledgeBase,
) (*types.KnowledgeBase, error) {
	return s.create(kb)
}

func (s evaluationStartupKB) DeleteKnowledgeBase(ctx context.Context, id string) error {
	return s.remove(ctx, id)
}

func TestEvaluationStartupFailureCleansOnlyTemporaryKB(t *testing.T) {
	for _, name := range []string{"source KB", "default KB", "canceled request", "cleanup failure"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(types.WithExecutionTenant(t.Context(), 7))
			defer cancel()
			var deleted []string
			calls := 0
			service := &EvaluationService{
				modelService: evaluationStartupModels{list: func() ([]*types.Model, error) {
					calls++
					if name == "default KB" && calls == 1 {
						return []*types.Model{
							{ID: "embedding", Type: types.ModelTypeEmbedding, Status: types.ModelStatusActive},
							{ID: "chat", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive},
						}, nil
					}
					return nil, nil
				}},
				knowledgeBaseService: evaluationStartupKB{
					get: func(id string) (*types.KnowledgeBase, error) {
						require.Equal(t, "source-kb", id)
						return &types.KnowledgeBase{ID: id, EmbeddingModelID: "embedding"}, nil
					},
					create: func(kb *types.KnowledgeBase) (*types.KnowledgeBase, error) {
						require.Empty(t, kb.ID)
						if name == "canceled request" {
							cancel()
						}
						return &types.KnowledgeBase{ID: "temporary-kb", TenantID: 7}, nil
					},
					remove: func(cleanupCtx context.Context, id string) error {
						require.NoError(t, cleanupCtx.Err())
						require.Equal(t, uint64(7), types.MustTenantIDFromContext(cleanupCtx))
						deadline, ok := cleanupCtx.Deadline()
						require.True(t, ok)
						require.WithinDuration(t, time.Now().Add(10*time.Second), deadline, time.Second)
						deleted = append(deleted, id)
						if name == "cleanup failure" {
							return errors.New("cleanup unavailable")
						}
						return nil
					},
				},
			}
			kbID := "source-kb"
			if name == "default KB" {
				kbID = ""
			}
			detail, err := service.Evaluation(ctx, "default", kbID, "", "explicit-rerank")
			require.Nil(t, detail)
			require.ErrorContains(t, err, "no default chat model found")
			require.Equal(t, []string{"temporary-kb"}, deleted)
		})
	}
}

func TestEvaluationStartupRejectsMissingKBWithoutDeletingSource(t *testing.T) {
	for _, name := range []string{"create error", "nil created KB", "empty created ID", "nil source KB"} {
		t.Run(name, func(t *testing.T) {
			service := &EvaluationService{knowledgeBaseService: evaluationStartupKB{
				get: func(id string) (*types.KnowledgeBase, error) {
					if name == "nil source KB" {
						return nil, nil
					}
					return &types.KnowledgeBase{ID: id}, nil
				},
				create: func(*types.KnowledgeBase) (*types.KnowledgeBase, error) {
					if name == "create error" {
						return nil, errors.New("creation unavailable")
					}
					if name == "empty created ID" {
						return &types.KnowledgeBase{}, nil
					}
					return nil, nil
				},
				remove: func(context.Context, string) error {
					t.Fatal("no owned temporary KB exists to delete")
					return nil
				},
			}}
			detail, err := service.Evaluation(types.WithExecutionTenant(t.Context(), 7), "default", "source-kb", "", "")
			require.Nil(t, detail)
			require.Error(t, err)
		})
	}
}

func TestEvaluationStartupTransfersCleanupToWorker(t *testing.T) {
	deleted := make(chan string, 2)
	var deleteCount atomic.Int32
	service := &EvaluationService{
		config:  &config.Config{Conversation: &config.ConversationConfig{Summary: &config.SummaryConfig{}}},
		dataset: evaluationCleanupDataset{err: errors.New("dataset unavailable")},
		knowledgeBaseService: evaluationStartupKB{
			get: func(id string) (*types.KnowledgeBase, error) { return &types.KnowledgeBase{ID: id}, nil },
			create: func(*types.KnowledgeBase) (*types.KnowledgeBase, error) {
				return &types.KnowledgeBase{ID: "temporary-kb", TenantID: 7}, nil
			},
			remove: func(ctx context.Context, id string) error {
				deleteCount.Add(1)
				deleted <- id
				return ctx.Err()
			},
		},
		evaluationMemoryStorage: newEvaluationMemoryStorage(),
	}
	detail, err := service.Evaluation(
		types.WithExecutionTenant(t.Context(), 7), "default", "source-kb", "chat", "rerank",
	)
	require.NoError(t, err)
	select {
	case id := <-deleted:
		require.Equal(t, "temporary-kb", id)
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not clean up its temporary KB")
	}
	require.Eventually(t, func() bool {
		snapshot, getErr := service.evaluationMemoryStorage.get(detail.Task.ID)
		return getErr == nil && snapshot.Task.Status == types.EvaluationStatueFailed
	}, 5*time.Second, time.Millisecond)
	require.Equal(t, int32(1), deleteCount.Load(), "startup must transfer cleanup instead of deleting twice")
}
