package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

func TestEvaluationMemorySnapshotsDoNotAliasState(t *testing.T) {
	store := newEvaluationMemoryStorage()
	store.register(&types.EvaluationDetail{
		Task: &types.EvaluationTask{ID: "test", TenantID: 1},
		Params: &types.ChatManage{PipelineRequest: types.PipelineRequest{
			ChatModelID: "model", ParentSlotAggregation: true,
		}},
		Metric: &types.MetricResult{RetrievalMetrics: types.RetrievalMetrics{Recall: .5}},
	})
	first, err := store.get("test")
	require.NoError(t, err)
	first.Task.Finished = 100
	first.Params.ChatModelID = "changed"
	first.Params.ParentSlotAggregation = false
	first.Metric.RetrievalMetrics.Recall = -1
	second, err := store.get("test")
	require.NoError(t, err)
	require.Zero(t, second.Task.Finished)
	require.Equal(t, "model", second.Params.ChatModelID)
	require.True(t, second.Params.ParentSlotAggregation, "snapshot must preserve the retrieval mode")
	require.Equal(t, .5, second.Metric.RetrievalMetrics.Recall)

	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for range 100 {
				snapshot, err := store.get("test")
				if err != nil {
					t.Error(err)
					return
				}
				_, err = json.Marshal(snapshot)
				if err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	for i := range 100 {
		require.NoError(t, store.update("test", func(detail *types.EvaluationDetail) {
			detail.Task.Finished = i
			detail.Task.Status = types.EvaluationStatueRunning
			detail.Metric = &types.MetricResult{}
		}))
	}
	group.Wait()
}

type evaluationDatasetStub struct{ pairs []*types.QAPair }

func (s evaluationDatasetStub) GetDatasetByID(context.Context, string) ([]*types.QAPair, error) {
	return s.pairs, nil
}

func TestEvaluationEmptyDatasetDoesNotWriteKnowledge(t *testing.T) {
	kbService := &evaluationCleanupKB{}
	service := &EvaluationService{dataset: evaluationDatasetStub{}, knowledgeBaseService: kbService}
	detail := &types.EvaluationDetail{Task: &types.EvaluationTask{ID: "empty", DatasetID: "fixture"}}
	err := service.EvalDataset(context.Background(), detail, "isolated-kb")
	require.ErrorContains(t, err, "dataset is empty")
	require.Equal(t, []string{"isolated-kb"}, kbService.deletedIDs)
}

type evaluationKnowledgeRepoStub struct{ interfaces.KnowledgeRepository }

func (evaluationKnowledgeRepoStub) GetKnowledgeBatch(context.Context, uint64, []string) ([]*types.Knowledge, error) {
	return nil, nil // No external or persisted business knowledge exists in this test.
}

type evaluationKnowledgeStub struct{ interfaces.KnowledgeService }

func (evaluationKnowledgeStub) CreateKnowledgeFromPassageSync(
	context.Context, string, []string, string,
) (*types.Knowledge, error) {
	return &types.Knowledge{ID: "temporary"}, nil
}

func (evaluationKnowledgeStub) GetRepository() interfaces.KnowledgeRepository {
	return evaluationKnowledgeRepoStub{}
}

type evaluationKBStub struct {
	interfaces.KnowledgeBaseService
}

func (evaluationKBStub) DeleteKnowledgeBase(context.Context, string) error { return nil }

type evaluationSessionStub struct {
	interfaces.SessionService
	active, peak, calls atomic.Int32
	fail                bool
}

func (s *evaluationSessionStub) KnowledgeQAByEvent(
	ctx context.Context, cm *types.ChatManage, _ []types.EventType,
) error {
	s.calls.Add(1)
	active := s.active.Add(1)
	defer s.active.Add(-1)
	for previous := s.peak.Load(); active > previous; previous = s.peak.Load() {
		if s.peak.CompareAndSwap(previous, active) {
			break
		}
	}
	if s.fail {
		if cm.Query == "failure" {
			return errors.New("controlled model failure")
		}
		<-ctx.Done()
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Millisecond):
	}
	cm.ChatResponse = &types.ChatResponse{Content: "answer"}
	return nil
}

func TestEvaluationWorkersAreBoundedAndErrorsCancelRemainingWork(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "model_error"}[fail], func(t *testing.T) {
			pairs := make([]*types.QAPair, 8)
			for i := range pairs {
				pairs[i] = &types.QAPair{QID: i, Question: "question", PIDs: []int{0}, Passages: []string{"evidence"}}
			}
			pairs[0].Question = "failure"
			session := &evaluationSessionStub{fail: fail}
			storage := newEvaluationMemoryStorage()
			detail := &types.EvaluationDetail{
				Task:   &types.EvaluationTask{ID: "bounded", DatasetID: "fixture", TenantID: 1},
				Params: &types.ChatManage{},
			}
			storage.register(detail)
			service := &EvaluationService{
				dataset: evaluationDatasetStub{pairs: pairs}, knowledgeService: evaluationKnowledgeStub{},
				knowledgeBaseService: evaluationKBStub{}, sessionService: session, evaluationMemoryStorage: storage,
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ctx = types.WithExecutionTenant(ctx, 1)
			err := service.EvalDataset(ctx, detail, "isolated-kb")
			require.LessOrEqual(t, session.peak.Load(), int32(evaluationWorkerLimit))
			if fail {
				require.ErrorContains(t, err, "controlled model failure")
				require.LessOrEqual(t, session.calls.Load(), int32(evaluationWorkerLimit))
			} else {
				require.NoError(t, err)
				snapshot, err := storage.get("bounded")
				require.NoError(t, err)
				require.Equal(t, 8, snapshot.Task.Finished)
				require.NotNil(t, snapshot.Metric)
			}
		})
	}
}
