package service

import (
	"context"
	"encoding/json"
	"testing"

	evaldata "github.com/Tencent/WeKnora/internal/evaluation/dataset"
	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestEvaluationNegativeAllNegativeDatasetKeepsDistractors(t *testing.T) {
	db := datasetLibraryTestDB(t, "sqlite")
	provider := NewDatasetService(db).(*DatasetService)
	ctx := types.WithExecutionTenant(context.Background(), 1)
	bundle := datasetLibraryBundle()
	q := &bundle.Questions[0]
	q.Kind, q.ReferenceAnswer, q.RelevantPassageIDs, q.ExpectedCitations = "no-answer", "", nil, nil
	row, err := provider.ImportDatasetVersion(ctx, "negative-spec", bundle)
	require.NoError(t, err)
	reference := "jsonl:negative-spec:" + row.Version
	pairs, err := provider.GetDatasetForEvaluation(ctx, reference, "hybrid")
	require.NoError(t, err)
	_, err = getPassageList(pairs)
	require.Error(t, err, "the old gold-only fallback cannot represent an all-negative corpus")
	passages, err := evaluationPassageCorpus(ctx, provider, reference, pairs, true)
	require.NoError(t, err)
	require.Equal(t, []string{bundle.Corpus[0].Text, bundle.Corpus[1].Text}, passages)
	_, err = provider.GetDatasetByID(ctx, reference)
	require.Error(t, err, "legacy RAG admission stays strict")
}

func TestEvaluationNegativeProjectionKeepsFullCorpusAndLegacyAdmission(t *testing.T) {
	bundle := datasetLibraryBundle()
	q := bundle.Questions[0]
	q.Kind, q.ReferenceAnswer, q.RelevantPassageIDs, q.ExpectedCitations = "no-answer", "", nil, nil
	bundle.Questions = []evaldata.Question{q}
	pairs, err := evaluationDatasetPairsForMode(bundle, "hybrid")
	require.NoError(t, err)
	require.Len(t, pairs, 1)
	require.Empty(t, pairs[0].PIDs)
	_, err = legacyDatasetPairs(bundle)
	require.Error(t, err)
	for _, mode := range []string{"rag", "wiki", "mcp", "bm25"} {
		_, err := evaluationDatasetPairsForMode(bundle, mode)
		require.Error(t, err, "unsupported or undeclared modes must reject the complete run")
	}
	bundle.Questions[0].ExpectedAccess = "deny"
	_, err = evaluationDatasetPairsForMode(bundle, "hybrid")
	require.Error(t, err, "negative retrieval must not impersonate a permission evaluation")
}

func TestEvaluationNegativeReceiptPersistenceAndNoReplay(t *testing.T) {
	contract := evaluationRetrievalExpectationContract
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			for _, empty := range []bool{false, true} {
				name := map[bool]string{false: "false-positive", true: "true-negative"}[empty]
				t.Run(name, func(t *testing.T) {
					session := &evaluationRerankProbeSession{emptyRecall: empty}
					ctx, svc, row := evaluationRerankFixture(t, dialect, session)
					binding := evaluationBinding(ctx)
					binding.config.Mode = "hybrid"
					binding.config.RetrievalExpectationContract = contract
					binding.questions = []evaldata.Question{{
						Kind: "no-answer", ExpectedAccess: "allow",
					}}
					qa := &types.QAPair{Question: "unanswerable synthetic contract question"}
					err := svc.executeEvaluationQuestion(ctx, 0, qa, evaluationRerankChat())
					require.NoError(t, err)
					items, err := svc.runStore.Items(ctx, 1, row.ID)
					require.NoError(t, err)
					require.Len(t, items, 1)
					var observation evaluationObservation
					require.NoError(t, json.Unmarshal([]byte(items[0].OutcomeJSON), &observation))
					require.NotNil(t, observation.RetrievalExpectation)
					require.Equal(t, !empty, observation.RetrievalExpectation.FalsePositive)
					require.False(t, observation.GenerationExecuted)
					fresh := evaluationRerankChat()
					require.NoError(t, svc.executeEvaluationQuestion(ctx, 0, qa, fresh))
					require.EqualValues(t, 1, session.calls.Load(), "no replay")
					observation.RetrievalExpectation = nil
					err = validateRetainedEvaluationNegative(binding, 0, fresh, observation)
					require.Error(t, err)
					require.EqualValues(t, 1, session.calls.Load())
				})
			}
		})
	}
}

func TestEvaluationNegativeMetricsDoNotDiluteAnswerableScores(t *testing.T) {
	hook := NewHookMetric(3)
	for i := range 3 {
		hook.recordInit(i)
		hook.recordQaPair(i, &types.QAPair{PIDs: []int{7}, Passages: []string{"exact evidence"}})
		hook.recordSearchResult(i, []*types.SearchResult{{Content: "exact evidence"}})
	}
	hook.recordFinish(0)
	hook.recordRetrievalExpectation(1, &types.RetrievalExpectationResult{Evaluated: true, FalsePositive: true})
	hook.recordRetrievalExpectation(2, &types.RetrievalExpectationResult{Evaluated: true})
	hook.recordFinish(1)
	hook.recordFinish(2)
	result := hook.MetricResult()
	require.Equal(t, 1.0, result.RetrievalMetrics.Recall)
	require.True(t, *result.PositiveMetricsApplicable)
	negative := result.RetrievalNegativeMetrics
	require.Equal(t, 2, negative.EvaluatedNoAnswerCount)
	require.Equal(t, 1, negative.AnswerableEvaluatedCount)
	require.Equal(t, 1, negative.TrueNegativeCount)
	require.Equal(t, .5, *negative.FalsePositiveRate)
	negative.FalsePositiveCount = 99
	require.Equal(t, 1, hook.MetricResult().RetrievalNegativeMetrics.FalsePositiveCount)
	allNegative := NewHookMetric(1)
	allNegative.recordInit(0)
	allNegative.recordRetrievalExpectation(0, &types.RetrievalExpectationResult{Evaluated: true})
	allNegative.recordFinish(0)
	require.False(t, *allNegative.MetricResult().PositiveMetricsApplicable)
	require.Equal(t, 0.0, *allNegative.MetricResult().RetrievalNegativeMetrics.FalsePositiveRate)
}

func TestEvaluationNegativeUsesFinalSlotsIncludingUnknownHits(t *testing.T) {
	binding := &evaluationRunBinding{questions: []evaldata.Question{{Kind: "no-answer"}}}
	binding.config.Mode = "rerank"
	binding.config.RetrievalExpectationContract = evaluationRetrievalExpectationContract
	cm := &types.ChatManage{}
	cm.SearchResult = []*types.SearchResult{{Content: "distractor"}}
	result, err := evaluationNegativeResult(binding, 0, cm)
	require.NoError(t, err)
	require.False(t, result.FalsePositive, "initial candidates are not the final rerank result")
	cm.RerankResult = []*types.SearchResult{nil}
	result, err = evaluationNegativeResult(binding, 0, cm)
	require.NoError(t, err)
	require.True(t, result.FalsePositive, "an unknown returned slot is not an empty ranking")
	observed := evaluationObservation{RetrievalExpectation: result}
	require.NoError(t, validateRetainedEvaluationNegative(binding, 0, cm, observed))
	observed.GenerationExecuted = true
	require.Error(t, validateRetainedEvaluationNegative(binding, 0, cm, observed))
	observed.GenerationExecuted = false
	observed.RetrievalExpectation.FalsePositive = false
	require.Error(t, validateRetainedEvaluationNegative(binding, 0, cm, observed))
}

func TestEvaluationNegativeExecutionFailureNeverBecomesTrueNegative(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			ctx, svc, row := evaluationRerankFixture(t, dialect, &evaluationRerankProbeSession{})
			binding := evaluationBinding(ctx)
			binding.config.Mode = "hybrid"
			binding.config.RetrievalExpectationContract = evaluationRetrievalExpectationContract
			binding.questions = []evaldata.Question{{Kind: "no-answer", ExpectedAccess: "allow"}}
			source := &evaluationDegradedSearch{}
			svc.sessionService = &evaluationNativeSearchSession{source: source}
			cm := evaluationRerankChat()
			cm.SearchTargets = types.SearchTargets{{
				Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "isolated",
			}}
			qa := &types.QAPair{Question: "unanswerable synthetic contract question"}
			require.Error(t, svc.executeEvaluationQuestion(ctx, 0, qa, cm))
			items, err := svc.runStore.Items(ctx, 1, row.ID)
			require.NoError(t, err)
			require.Len(t, items, 1)
			require.Equal(t, "unknown", items[0].State)
			var observation evaluationObservation
			require.NoError(t, json.Unmarshal([]byte(items[0].OutcomeJSON), &observation))
			require.Nil(t, observation.RetrievalExpectation)
			require.ErrorIs(t, svc.executeEvaluationQuestion(ctx, 0, qa, cm), runs.ErrUnknown)
			require.EqualValues(t, 1, source.embeddings.Load())
			require.Zero(t, source.searches.Load())
		})
	}
}

func TestEvaluationNegativeUnsupportedRetainedModeMakesNoCalls(t *testing.T) {
	session := &evaluationRerankProbeSession{}
	ctx, svc, _ := evaluationRerankFixture(t, "sqlite", session)
	bound := evaluationBinding(ctx)
	bound.questions = []evaldata.Question{{Kind: "no-answer", ExpectedAccess: "allow"}}
	bound.config.Mode = "rag"
	bound.config.RetrievalExpectationContract = evaluationRetrievalExpectationContract
	require.Error(t, svc.executeEvaluationQuestion(ctx, 0, &types.QAPair{}, evaluationRerankChat()))
	require.Zero(t, session.calls.Load())
}

func TestEvaluationNegativeSnapshotsRetainIndependentMetrics(t *testing.T) {
	storage := newEvaluationMemoryStorage()
	rate, applicable := .5, false
	storage.register(&types.EvaluationDetail{
		Task: &types.EvaluationTask{ID: "snapshot"},
		Metric: &types.MetricResult{
			PositiveMetricsApplicable: &applicable,
			RetrievalNegativeMetrics: &types.RetrievalNegativeMetrics{
				FalsePositiveRate: &rate, FalsePositiveCount: 1,
			},
		},
	})
	one, err := storage.get("snapshot")
	require.NoError(t, err)
	*one.Metric.PositiveMetricsApplicable = true
	*one.Metric.RetrievalNegativeMetrics.FalsePositiveRate = 99
	one.Metric.RetrievalNegativeMetrics.FalsePositiveCount = 99
	two, err := storage.get("snapshot")
	require.NoError(t, err)
	require.False(t, *two.Metric.PositiveMetricsApplicable)
	require.Equal(t, .5, *two.Metric.RetrievalNegativeMetrics.FalsePositiveRate)
	require.Equal(t, 1, two.Metric.RetrievalNegativeMetrics.FalsePositiveCount)
}
