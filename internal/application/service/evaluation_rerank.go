package service

import "github.com/Tencent/WeKnora/internal/types"

// evaluationRerankFailure distinguishes a scored result (including threshold
// policies) from a useful interactive fallback that cannot prove rerank ran.
// Return only bounded categories, never the provider's raw error.
func evaluationRerankFailure(mode, modelID string, diagnostic *types.RerankDiagnostics) string {
	if mode != "rerank" {
		return ""
	}
	if diagnostic == nil {
		return "rerank_diagnostics_missing"
	}
	if modelID == "" {
		return "rerank_model_not_configured"
	}
	if diagnostic.ModelID != modelID {
		return "rerank_model_mismatch"
	}
	switch diagnostic.Outcome {
	case types.RerankOutcomeOK, types.RerankOutcomeThresholdDegraded,
		types.RerankOutcomeFallbackTop1, types.RerankOutcomeAllBelowThreshold:
		if !diagnostic.Applied {
			return "rerank_not_applied"
		}
		return ""
	case types.RerankOutcomeNoCandidates:
		if diagnostic.CandidateCount != 0 {
			return "rerank_candidate_count_mismatch"
		}
		return ""
	case types.RerankOutcomeModelError:
		return "rerank_model_error"
	case types.RerankOutcomeModelUnavailable:
		return "rerank_model_unavailable"
	case types.RerankOutcomeNoModel:
		return "rerank_no_model"
	case types.RerankOutcomeDisabled:
		return "rerank_disabled"
	default:
		return "rerank_outcome_unrecognized"
	}
}

func evaluationRerankDiagnostic(diagnostic *types.RerankDiagnostics) *types.RerankDiagnostics {
	if diagnostic == nil {
		return nil
	}
	safe := *diagnostic
	// URLs and request errors can contain provider credentials. Retain outcome,
	// model identity, thresholds and counts without persisting that raw string.
	safe.Error = ""
	return &safe
}

// An explicit rerank run scores the final ranking, including an honestly empty
// result. The legacy metric hook may otherwise fall back to initial recall.
func evaluationMetricSearch(mode string, cm *types.ChatManage) []*types.SearchResult {
	if mode == "rerank" {
		return cm.RerankResult
	}
	return cm.SearchResult
}

func evaluationRerankCanSkipEmpty(mode, modelID string, cm *types.ChatManage) bool {
	return mode == "rerank" && modelID != "" && cm.RerankDiagnostics == nil &&
		len(cm.SearchResult) == 0 && len(cm.RerankResult) == 0
}

func evaluationRerankObservedFailure(mode, modelID string, cm *types.ChatManage, skippedEmpty bool) string {
	if skippedEmpty && evaluationRerankCanSkipEmpty(mode, modelID, cm) {
		return ""
	}
	return evaluationRerankFailure(mode, modelID, cm.RerankDiagnostics)
}
