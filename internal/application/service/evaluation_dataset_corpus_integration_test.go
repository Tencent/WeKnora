package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type evaluationDatasetCorpusCapture struct {
	evaluationCleanupKnowledge
	passages []string
	err      error
}

func (s *evaluationDatasetCorpusCapture) CreateKnowledgeFromPassageSync(
	_ context.Context, _ string, passages []string, _ string,
) (*types.Knowledge, error) {
	s.passages = append([]string(nil), passages...)
	return nil, s.err
}

func TestEvaluationDatasetActualEngineReceivesDistractorCorpus(t *testing.T) {
	db := datasetLibraryTestDB(t, "sqlite")
	dataset := NewDatasetService(db).(*DatasetService)
	ctx := types.WithExecutionTenant(context.Background(), 1)
	bundle := datasetLibraryBundle()
	version, err := dataset.ImportDatasetVersion(ctx, "complete-corpus", bundle)
	require.NoError(t, err)
	stop := errors.New("stop before any real indexing or model call")
	indexer := &evaluationDatasetCorpusCapture{err: stop}
	kb := &evaluationCleanupKB{}
	e := &EvaluationService{
		dataset: dataset, knowledgeService: indexer,
		knowledgeBaseService: kb, evaluationMemoryStorage: newEvaluationMemoryStorage(),
	}
	detail := &types.EvaluationDetail{Task: &types.EvaluationTask{
		ID: "test", TenantID: 1, DatasetID: "jsonl:complete-corpus:" + version.Version,
	}}
	e.evaluationMemoryStorage.register(detail)
	err = e.EvalDataset(ctx, detail, "isolated-temporary-kb")
	require.ErrorIs(t, err, stop)
	require.Equal(t, []string{bundle.Corpus[0].Text, bundle.Corpus[1].Text}, indexer.passages)
	require.Equal(t, []string{"isolated-temporary-kb"}, kb.deletedIDs)
}
