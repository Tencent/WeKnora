package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	evaldata "github.com/Tencent/WeKnora/internal/evaluation/dataset"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func duplicateDistractorBundle() *evaldata.Bundle {
	bundle := datasetLibraryBundle()
	duplicate := bundle.Corpus[1]
	duplicate.ID = "second-distractor"
	duplicate.Source = evaldata.Citation{DocumentID: "other-source", DocumentVersion: "fixture-v1"}
	bundle.Corpus = append(bundle.Corpus, duplicate)
	return bundle
}

func addDuplicateCorpusPassage(bundle *evaldata.Bundle, id, text string) {
	digest := sha256.Sum256([]byte(text))
	bundle.Corpus = append(bundle.Corpus, evaldata.Passage{
		ID: id, Text: text, Source: bundle.Corpus[0].Source, ContentSHA256: hex.EncodeToString(digest[:]),
	})
}

func TestEvaluationDatasetDuplicateDistractorAdmissionContract(t *testing.T) {
	cases := []string{
		"unrelated_duplicate", "unrelated_across_questions", "unique_corpus", "duplicate_gold",
		"duplicate_contains_gold", "duplicate_gold_fragment", "no_answer", "permission_denied",
	}
	for _, kind := range cases {
		t.Run(kind, func(t *testing.T) {
			bundle := duplicateDistractorBundle()
			wantError := false
			switch kind {
			case "unique_corpus":
				bundle = datasetLibraryBundle()
			case "unrelated_across_questions":
				addDuplicateCorpusPassage(bundle, "second-evidence", "Another independent standard answer")
				question := bundle.Questions[0]
				question.ID = "second-question"
				question.RelevantPassageIDs = []string{"second-evidence"}
				bundle.Questions = append(bundle.Questions, question)
			case "duplicate_gold":
				addDuplicateCorpusPassage(bundle, "duplicate-standard", bundle.Corpus[0].Text)
				wantError = true
			case "duplicate_contains_gold", "duplicate_gold_fragment":
				text := "prefix " + bundle.Corpus[0].Text + " suffix"
				if kind == "duplicate_gold_fragment" {
					text = "Private fixture"
				}
				addDuplicateCorpusPassage(bundle, "ambiguous-one", text)
				addDuplicateCorpusPassage(bundle, "ambiguous-two", text)
				wantError = true
			case "no_answer", "permission_denied":
				question := &bundle.Questions[0]
				question.Kind = "no-answer"
				question.RelevantPassageIDs, question.ExpectedCitations = nil, nil
				if kind == "permission_denied" {
					question.Kind, question.ExpectedAccess = "permission-denied", "deny"
					question.ForbiddenPassageIDs = []string{bundle.Corpus[0].ID}
					question.Fixture = &evaldata.PermissionFixture{ActorScope: "a", TargetScope: "b"}
				}
				wantError = true
			}
			require.NoError(t, bundle.Validate())
			pairs, err := legacyDatasetPairs(bundle)
			if wantError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err, "unrelated duplicate rows must not prevent a complete distractor corpus")
			require.Len(t, pairs, len(bundle.Questions))
			require.Equal(t, []int{0}, pairs[0].PIDs, "distractors never become standard evidence")
			if len(pairs) == 2 {
				require.Equal(t, []int{3}, pairs[1].PIDs)
			}
		})
	}
}

func TestEvaluationDatasetDuplicateDistractorRuntimeCorpus(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := datasetLibraryTestDB(t, dialect)
			dataset := NewDatasetService(db).(*DatasetService)
			ctx := types.WithExecutionTenant(t.Context(), 1)
			bundle := duplicateDistractorBundle()
			version, err := dataset.ImportDatasetVersion(ctx, "duplicate-corpus", bundle)
			require.NoError(t, err)
			reference := "jsonl:duplicate-corpus:" + version.Version
			require.NoError(t, dataset.ValidateDatasetForEvaluation(ctx, reference))
			stop := errors.New("bounded fixture stops before any model or index call")
			indexer := &evaluationDatasetCorpusCapture{err: stop}
			evaluator := &EvaluationService{
				dataset: dataset, knowledgeService: indexer, knowledgeBaseService: &evaluationCleanupKB{},
				evaluationMemoryStorage: newEvaluationMemoryStorage(),
			}
			detail := &types.EvaluationDetail{Task: &types.EvaluationTask{
				ID: "duplicate-corpus-run", TenantID: 1, DatasetID: reference,
			}}
			evaluator.evaluationMemoryStorage.register(detail)
			require.ErrorIs(t, evaluator.EvalDataset(ctx, detail, "isolated-corpus"), stop)
			require.Equal(t, []string{
				bundle.Corpus[0].Text, bundle.Corpus[1].Text, bundle.Corpus[2].Text,
			}, indexer.passages, "do not drop or alter either duplicate distractor")
		})
	}
}

func TestEvaluationDatasetDuplicateDistractorRankSlots(t *testing.T) {
	bundle := duplicateDistractorBundle()
	pairs, err := legacyDatasetPairs(bundle)
	require.NoError(t, err)
	hook := NewHookMetric(1)
	hook.recordInit(0)
	hook.recordQaPair(0, pairs[0])
	hook.recordSearchResult(0, []*types.SearchResult{
		{Content: bundle.Corpus[1].Text}, {Content: bundle.Corpus[2].Text}, {Content: bundle.Corpus[0].Text},
	})
	hook.recordFinish(0)
	result := hook.MetricResult().RetrievalMetrics
	require.InDelta(t, 1.0/3, result.Precision, 1e-9)
	require.InDelta(t, 1.0/3, result.MRR, 1e-9)
	require.EqualValues(t, 1, result.Recall)
}
