package service

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"testing/synctest"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type evaluationConcurrentDataset struct {
	interfaces.DatasetService
}

func (evaluationConcurrentDataset) GetDatasetByID(context.Context, string) ([]*types.QAPair, error) {
	return []*types.QAPair{
		{Question: "hit", PIDs: []int{0}, Passages: []string{"passage"}},
		{Question: "miss", PIDs: []int{1}, Passages: []string{"other"}},
		{Question: "last", PIDs: []int{2}, Passages: []string{"last"}},
	}, nil
}

type evaluationConcurrentSession struct {
	interfaces.SessionService
	first, last chan struct{}
	lastErr     error
}

func (s *evaluationConcurrentSession) KnowledgeQAByEvent(
	_ context.Context, cm *types.ChatManage, _ []types.EventType,
) error {
	if cm.Query == "last" {
		<-s.last
		return s.lastErr
	}
	<-s.first
	cm.SearchResult = []*types.SearchResult{{Content: "passage"}}
	return nil
}

func TestEvalDatasetConcurrentProgress(t *testing.T) {
	previous := runtime.GOMAXPROCS(4)
	t.Cleanup(func() { runtime.GOMAXPROCS(previous) })
	for _, tc := range []struct {
		name     string
		lastErr  error
		finished int
	}{
		{"success", nil, 3},
		{"failed question is not counted", errors.New("QA failed"), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				session := &evaluationConcurrentSession{
					first: make(chan struct{}), last: make(chan struct{}), lastErr: tc.lastErr,
				}
				knowledge := &types.Knowledge{ID: "knowledge-1", TenantID: 7, KnowledgeBaseID: "kb-1"}
				svc := &EvaluationService{
					dataset:        evaluationConcurrentDataset{},
					sessionService: session,
					knowledgeService: &evaluationCleanupKnowledge{
						repo: &evaluationCleanupKnowledgeRepo{knowledge: knowledge}, knowledge: knowledge,
					},
					knowledgeBaseService:    &evaluationCleanupKB{},
					evaluationMemoryStorage: newEvaluationMemoryStorage(),
				}
				detail := &types.EvaluationDetail{
					Task:   &types.EvaluationTask{ID: "task-1", DatasetID: "dataset-1"},
					Params: &types.ChatManage{},
				}
				svc.evaluationMemoryStorage.register(detail)
				done := make(chan error, 1)
				ctx := types.WithExecutionTenant(t.Context(), 7)
				go func() { done <- svc.EvalDataset(ctx, detail, "kb-1") }()
				synctest.Wait()
				close(session.first)
				synctest.Wait()

				// Observe both workers before the final update can mask lost progress.
				finished, metric := detail.Task.Finished, detail.Metric
				close(session.last)
				require.ErrorIs(t, <-done, tc.lastErr)
				require.Equal(t, 2, finished)
				require.NotNil(t, metric)
				require.Equal(t, 0.5, metric.RetrievalMetrics.Precision)
				require.Equal(t, tc.finished, detail.Task.Finished)
				require.NotNil(t, detail.Metric)
				require.InDelta(t, 1/float64(tc.finished), detail.Metric.RetrievalMetrics.Precision, 1e-9)
			})
		})
	}
}

func TestEvaluationProgressIgnoresLateWorker(t *testing.T) {
	storage := newEvaluationMemoryStorage()
	detail := &types.EvaluationDetail{Task: &types.EvaluationTask{ID: "task", Total: 3}}
	storage.register(detail)
	first := &types.MetricResult{RetrievalMetrics: types.RetrievalMetrics{Precision: 1}}
	second := &types.MetricResult{RetrievalMetrics: types.RetrievalMetrics{Precision: 0.5}}

	// The first worker was preempted between taking its snapshot and publishing it.
	storage.updateProgress(t.Context(), "task", 2, second)
	storage.updateProgress(t.Context(), "task", 1, first)
	require.Equal(t, 2, detail.Task.Finished)
	require.Equal(t, second, detail.Metric)
}
