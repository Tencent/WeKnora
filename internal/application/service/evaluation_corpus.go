package service

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	evaldata "github.com/Tencent/WeKnora/internal/evaluation/dataset"
	"github.com/Tencent/WeKnora/internal/types"
)

// getPassageList orders existing passages by their dataset IDs without allocating
// placeholders up to the largest ID. Metrics retain the original QA passage IDs
// and map retrieved content rather than using the new chunk's ordinal index.
func getPassageList(dataset []*types.QAPair) ([]string, error) {
	byID := make(map[int]string)
	for _, pair := range dataset {
		if pair == nil {
			return nil, errors.New("evaluation dataset contains a nil QA pair")
		}
		if len(pair.PIDs) != len(pair.Passages) {
			return nil, fmt.Errorf("evaluation question %d has mismatched passage IDs and texts", pair.QID)
		}
		for i, id := range pair.PIDs {
			text := pair.Passages[i]
			if strings.TrimSpace(text) == "" {
				return nil, fmt.Errorf("evaluation passage %d is empty", id)
			}
			if previous, exists := byID[id]; exists && previous != text {
				return nil, fmt.Errorf("evaluation passage %d has conflicting texts", id)
			}
			byID[id] = text
		}
	}
	if len(byID) == 0 {
		return nil, errors.New("evaluation passage corpus is empty")
	}
	ids := make([]int, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	passages := make([]string, 0, len(ids))
	for _, id := range ids {
		passages = append(passages, byID[id])
	}
	return passages, nil
}

// evaluationPassageMatchesContent preserves the legacy metric's text matching
// contract. Admission must use the same rule when checking duplicate distractors.
func evaluationPassageMatchesContent(passage, content string) bool {
	return evaldata.LegacyContentMatches(passage, content)
}

func validateDuplicateEvaluationPassages(counts map[string]int, pairs []*types.QAPair) error {
	var passages []string
	for _, pair := range pairs {
		if pair == nil {
			return errors.New("evaluation contains a nil question")
		}
		passages = append(passages, pair.Passages...)
	}
	return evaldata.ValidateLegacyDuplicates(counts, passages)
}
