package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type evaluationCleanupDataset struct {
	interfaces.DatasetService
	pairs []*types.QAPair
	err   error
}

func (d evaluationCleanupDataset) GetDatasetByID(context.Context, string) ([]*types.QAPair, error) {
	return d.pairs, d.err
}

type evaluationCleanupKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	knowledge *types.Knowledge
}

func (r *evaluationCleanupKnowledgeRepo) GetKnowledgeBatch(
	context.Context, uint64, []string,
) ([]*types.Knowledge, error) {
	if r.knowledge == nil {
		return nil, nil
	}
	return []*types.Knowledge{r.knowledge}, nil
}

type evaluationCleanupKnowledge struct {
	interfaces.KnowledgeService
	repo        *evaluationCleanupKnowledgeRepo
	knowledge   *types.Knowledge
	createErr   error
	cancel      context.CancelFunc
	createCalls int
	deletedIDs  []string
}

func (s *evaluationCleanupKnowledge) CreateKnowledgeFromPassageSync(
	context.Context, string, []string, string,
) (*types.Knowledge, error) {
	s.createCalls++
	if s.cancel != nil {
		s.cancel()
	}
	return s.knowledge, s.createErr
}

func (s *evaluationCleanupKnowledge) GetRepository() interfaces.KnowledgeRepository {
	return s.repo
}

func (s *evaluationCleanupKnowledge) DeleteKnowledgeList(ctx context.Context, ids []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.deletedIDs = append(s.deletedIDs, ids...)
	return nil
}

type evaluationCleanupKB struct {
	interfaces.KnowledgeBaseService
	deletedIDs []string
}

func (s *evaluationCleanupKB) DeleteKnowledgeBase(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.deletedIDs = append(s.deletedIDs, id)
	return nil
}

func TestEvaluationCleansUpFailedTemporaryResources(t *testing.T) {
	processingErr := errors.New("indexing failed")
	datasetErr := errors.New("dataset unavailable")
	for _, tc := range []struct {
		name                            string
		withoutKnowledge, cancel, empty bool
		invalidCorpus, nilPair          bool
		createErr, datasetErr           error
		wantCreate                      int
		wantKnowledgeIDs                []string
	}{
		{
			name: "processing failure", createErr: processingErr, wantCreate: 1,
			wantKnowledgeIDs: []string{"knowledge-1"},
		},
		{name: "failure without knowledge", withoutKnowledge: true, createErr: processingErr, wantCreate: 1},
		{name: "nil knowledge without error", withoutKnowledge: true, wantCreate: 1},
		{
			name: "canceled processing", createErr: context.Canceled, cancel: true, wantCreate: 1,
			wantKnowledgeIDs: []string{"knowledge-1"},
		},
		{name: "dataset failure", datasetErr: datasetErr},
		{name: "empty dataset", empty: true},
		{name: "invalid corpus", invalidCorpus: true},
		{name: "nil QA pair", nilPair: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(types.WithExecutionTenant(t.Context(), 7))
			defer cancel()
			knowledge := &types.Knowledge{ID: "knowledge-1", TenantID: 7, KnowledgeBaseID: "kb-1"}
			if tc.withoutKnowledge {
				knowledge = nil
			}
			knowledgeSvc := &evaluationCleanupKnowledge{
				repo:      &evaluationCleanupKnowledgeRepo{knowledge: knowledge},
				knowledge: knowledge, createErr: tc.createErr,
			}
			if tc.cancel {
				knowledgeSvc.cancel = cancel
			}
			pairs := []*types.QAPair{{QID: 1, Question: "q", PIDs: []int{0}, Passages: []string{"p"}, Answer: "a"}}
			if tc.empty {
				pairs = nil
			}
			if tc.invalidCorpus {
				pairs[0].PIDs = nil
			}
			if tc.nilPair {
				pairs = []*types.QAPair{nil}
			}
			kbSvc := &evaluationCleanupKB{}
			svc := &EvaluationService{
				dataset: evaluationCleanupDataset{pairs: pairs, err: tc.datasetErr}, knowledgeService: knowledgeSvc,
				knowledgeBaseService: kbSvc, evaluationMemoryStorage: newEvaluationMemoryStorage(),
			}
			detail := &types.EvaluationDetail{Task: &types.EvaluationTask{ID: "task-1", DatasetID: "dataset-1"}}
			svc.evaluationMemoryStorage.register(detail)
			err := svc.EvalDataset(ctx, detail, "kb-1")
			require.Error(t, err)
			if tc.createErr != nil {
				require.ErrorIs(t, err, tc.createErr)
			}
			if tc.datasetErr != nil {
				require.ErrorIs(t, err, tc.datasetErr)
			}
			require.Equal(t, tc.wantCreate, knowledgeSvc.createCalls)
			require.Equal(t, tc.wantKnowledgeIDs, knowledgeSvc.deletedIDs)
			require.Equal(t, []string{"kb-1"}, kbSvc.deletedIDs,
				"cleanup must have a live bounded context even after caller cancellation")
		})
	}
}
