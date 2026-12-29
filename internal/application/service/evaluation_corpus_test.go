package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/parquet-go/parquet-go"
	"github.com/stretchr/testify/require"
)

type evaluationCorpusIndexer struct {
	evaluationCleanupKnowledge
	passages []string
}

func (s *evaluationCorpusIndexer) CreateKnowledgeFromPassageSync(
	_ context.Context, _ string, passages []string, _ string,
) (*types.Knowledge, error) {
	s.passages = passages
	return nil, s.createErr
}

func TestEvalDatasetIndexesFullCorpus(t *testing.T) {
	const relevant = "Rotate expired certificates using the platform runbook."
	const distractor = "CSV reports can be exported from the analytics page."
	dir := t.TempDir()
	t.Chdir(dir)
	dataDir := filepath.Join(dir, "dataset", "samples")
	require.NoError(t, os.MkdirAll(dataDir, 0o755))

	require.NoError(t, parquet.WriteFile(filepath.Join(dataDir, "queries.parquet"), []TextInfo{
		{ID: 1, Text: "How should an expired certificate be handled?"},
	}))
	require.NoError(t, parquet.WriteFile(filepath.Join(dataDir, "corpus.parquet"), []TextInfo{
		{ID: 200, Text: distractor},
		{ID: 3, Text: relevant},
	}))
	require.NoError(t, parquet.WriteFile(filepath.Join(dataDir, "answers.parquet"), []TextInfo{
		{ID: 1, Text: "Rotate the certificate."},
	}))
	require.NoError(t, parquet.WriteFile(filepath.Join(dataDir, "qrels.parquet"), []RelsInfo{
		{QID: 1, PID: 3},
	}))
	require.NoError(t, parquet.WriteFile(filepath.Join(dataDir, "qas.parquet"), []QaInfo{
		{QID: 1, AID: 1},
	}))

	indexErr := errors.New("test stops at the indexing boundary")
	indexer := &evaluationCorpusIndexer{evaluationCleanupKnowledge: evaluationCleanupKnowledge{createErr: indexErr}}
	kb := &evaluationCleanupKB{}
	svc := &EvaluationService{
		dataset: &DatasetService{}, knowledgeService: indexer,
		knowledgeBaseService: kb, evaluationMemoryStorage: newEvaluationMemoryStorage(),
	}
	detail := &types.EvaluationDetail{Task: &types.EvaluationTask{ID: "task-1", DatasetID: "default"}}
	svc.evaluationMemoryStorage.register(detail)

	require.ErrorIs(t, svc.EvalDataset(types.WithExecutionTenant(t.Context(), 7), detail, "kb-1"), indexErr)
	require.Equal(t, []string{relevant, distractor}, indexer.passages)
	require.Equal(t, []string{"kb-1"}, kb.deletedIDs)
}
