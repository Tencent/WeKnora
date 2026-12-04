package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestEvaluationRerankOutcomeRequiresActualConfiguredModel(t *testing.T) {
	for _, outcome := range []types.RerankOutcome{
		types.RerankOutcomeModelError, types.RerankOutcomeModelUnavailable,
		types.RerankOutcomeNoModel, types.RerankOutcomeDisabled, "private provider message",
	} {
		t.Run(string(outcome), func(t *testing.T) {
			diagnostic := &types.RerankDiagnostics{ModelID: "frozen", Outcome: outcome}
			failure := evaluationRerankFailure("rerank", "frozen", diagnostic)
			require.NotEmpty(t, failure)
			require.NotContains(t, failure, "private")
		})
	}
	require.NotEmpty(t, evaluationRerankFailure("rerank", "frozen", nil))
	require.NotEmpty(t, evaluationRerankFailure("rerank", "", &types.RerankDiagnostics{}))
	require.NotEmpty(t, evaluationRerankFailure("rerank", "frozen", &types.RerankDiagnostics{
		ModelID: "different", Outcome: types.RerankOutcomeOK, Applied: true,
	}))
	require.NotEmpty(t, evaluationRerankFailure("rerank", "frozen", &types.RerankDiagnostics{
		ModelID: "frozen", Outcome: types.RerankOutcomeOK, Applied: false,
	}))
}

func TestEvaluationRerankOutcomeRetainsScoredThresholdPolicies(t *testing.T) {
	for _, outcome := range []types.RerankOutcome{
		types.RerankOutcomeOK, types.RerankOutcomeThresholdDegraded,
		types.RerankOutcomeFallbackTop1, types.RerankOutcomeAllBelowThreshold,
	} {
		diagnostic := &types.RerankDiagnostics{ModelID: "frozen", Outcome: outcome, Applied: true}
		require.Empty(t, evaluationRerankFailure("rerank", "frozen", diagnostic))
	}
	diagnostic := &types.RerankDiagnostics{ModelID: "frozen", Outcome: types.RerankOutcomeNoCandidates}
	require.Empty(t, evaluationRerankFailure("rerank", "frozen", diagnostic))
	diagnostic.CandidateCount = 2
	require.NotEmpty(t, evaluationRerankFailure("rerank", "frozen", diagnostic))
	for _, mode := range []string{"bm25", "vector", "hybrid", "rag"} {
		require.Empty(t, evaluationRerankFailure(mode, "", nil), "other modes do not require a rerank call")
	}
}

func TestEvaluationRerankDiagnosticKeepsEvidenceWithoutRawProviderError(t *testing.T) {
	diagnostic := &types.RerankDiagnostics{
		ModelID: "frozen", Outcome: types.RerankOutcomeModelError, Error: "private-provider-key",
		Threshold: .5, EffectiveThreshold: .35, CandidateCount: 10, ResultCount: 5,
	}
	safe := evaluationRerankDiagnostic(diagnostic)
	require.Empty(t, safe.Error)
	require.Equal(t, "private-provider-key", diagnostic.Error)
	require.Equal(t, diagnostic.Outcome, safe.Outcome)
	require.Equal(t, diagnostic.Threshold, safe.Threshold)
	require.Equal(t, diagnostic.EffectiveThreshold, safe.EffectiveThreshold)
	require.Equal(t, diagnostic.CandidateCount, safe.CandidateCount)
	require.Equal(t, diagnostic.ResultCount, safe.ResultCount)
	require.Nil(t, evaluationRerankDiagnostic(nil))
}

func TestEvaluationRerankMetricUsesAnEmptyFinalRanking(t *testing.T) {
	cm := &types.ChatManage{}
	cm.SearchResult = []*types.SearchResult{{Content: "initial recall"}}
	require.Empty(t, evaluationMetricSearch("rerank", cm), "zero final results are not successful initial recall")
	for _, mode := range []string{"bm25", "vector", "hybrid", "rag"} {
		require.Equal(t, cm.SearchResult, evaluationMetricSearch(mode, cm))
	}
	cm.RerankResult = []*types.SearchResult{{Content: "actually ranked"}}
	require.Equal(t, cm.RerankResult, evaluationMetricSearch("rerank", cm))
}

func TestEvaluationRerankEmptyRecallIsExplicitWithoutInventingModelExecution(t *testing.T) {
	cm := &types.ChatManage{}
	require.True(t, evaluationRerankCanSkipEmpty("rerank", "frozen", cm))
	require.Empty(t, evaluationRerankObservedFailure("rerank", "frozen", cm, true))
	require.NotEmpty(t, evaluationRerankObservedFailure("rerank", "frozen", cm, false), "legacy evidence stays unknown")
	require.False(t, evaluationRerankCanSkipEmpty("rerank", "", cm))
	cm.SearchResult = []*types.SearchResult{{Content: "candidate"}}
	require.NotEmpty(t, evaluationRerankObservedFailure("rerank", "frozen", cm, true))
	cm.SearchResult = nil
	cm.RerankDiagnostics = &types.RerankDiagnostics{ModelID: "frozen", Outcome: types.RerankOutcomeModelError}
	require.NotEmpty(t, evaluationRerankObservedFailure("rerank", "frozen", cm, true))
}
