package service

import (
	"context"
	"errors"

	evaldata "github.com/Tencent/WeKnora/internal/evaluation/dataset"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const evaluationRetrievalExpectationContract = "retrieval-no-answer-v1"

func evaluationHasNegative(questions []evaldata.Question) bool {
	for _, q := range questions {
		if q.Kind == "no-answer" {
			return true
		}
	}
	return false
}

func (e *EvaluationService) evaluationDatasetPairs(
	ctx context.Context, reference, mode string,
) ([]*types.QAPair, error) {
	if mode != "" {
		if provider, ok := e.dataset.(interfaces.EvaluationDatasetModeProvider); ok {
			return provider.GetDatasetForEvaluation(ctx, reference, mode)
		}
	}
	if admission, ok := e.dataset.(interfaces.EvaluationDatasetAdmission); ok {
		if err := admission.ValidateDatasetForEvaluation(ctx, reference); err != nil {
			return nil, err
		}
	}
	return e.dataset.GetDatasetByID(ctx, reference)
}

func evaluationNegativeExpected(b *evaluationRunBinding, index int) bool {
	return b != nil && index >= 0 && index < len(b.questions) && b.questions[index].Kind == "no-answer"
}

func evaluationNegativeResult(
	b *evaluationRunBinding, index int, cm *types.ChatManage,
) (*types.RetrievalExpectationResult, error) {
	if !evaluationNegativeExpected(b, index) {
		return nil, nil
	}
	mode := b.config.Mode
	if b.config.RetrievalExpectationContract != evaluationRetrievalExpectationContract ||
		(mode != "bm25" && mode != "vector" && mode != "hybrid" && mode != "rerank") {
		return nil, errors.New("retained_retrieval_expectation_contract_unverified")
	}
	final := evaluationMetricSearch(mode, cm)
	return &types.RetrievalExpectationResult{
		ContractVersion: evaluationRetrievalExpectationContract,
		Kind:            "no-answer", Expectation: "empty-final-ranking", Evaluated: true,
		InitialCandidateCount: len(cm.SearchResult),
		FinalReturnedSlots:    len(final), FalsePositive: len(final) > 0,
	}, nil
}

func validateRetainedEvaluationNegative(
	b *evaluationRunBinding, index int, cm *types.ChatManage, observation evaluationObservation,
) error {
	if !evaluationNegativeExpected(b, index) {
		return nil
	}
	expected, err := evaluationNegativeResult(b, index, cm)
	if err != nil {
		return err
	}
	if observation.GenerationExecuted || observation.FailureReason != "" ||
		observation.RetrievalExpectation == nil || *observation.RetrievalExpectation != *expected {
		return errors.New("retained_retrieval_expectation_unverified")
	}
	return nil
}
