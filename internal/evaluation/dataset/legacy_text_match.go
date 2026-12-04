package dataset

import (
	"errors"
	"strings"
)

// LegacyContentMatches is the evaluator's existing text-matching contract.
// It does not establish document, citation or authorization identity.
func LegacyContentMatches(passage, content string) bool {
	return passage != "" && content != "" &&
		(strings.Contains(passage, content) || strings.Contains(content, passage))
}

// ValidateLegacyDuplicates permits repeated distractors only when none can
// match any standard evidence under the evaluator's unchanged matching rule.
// Callers must retain every corpus record and separately validate access/kind.
func ValidateLegacyDuplicates(counts map[string]int, passages []string) error {
	duplicates := make([]string, 0)
	var duplicateBytes int64
	for text, count := range counts {
		if count > 1 {
			duplicates = append(duplicates, text)
			duplicateBytes += int64(len(text))
		}
	}
	if len(duplicates) == 0 {
		return nil
	}
	gold := make(map[string]struct{})
	var goldBytes int64
	for _, passage := range passages {
		if _, exists := gold[passage]; !exists && passage != "" {
			gold[passage] = struct{}{}
			goldBytes += int64(len(passage))
		}
	}
	if len(gold) == 0 {
		return errors.New("evaluation duplicate verification requires standard evidence")
	}
	// Bound conservative byte work and comparison count before substring scans.
	// JSONL admission itself permits much larger corpora than one bounded run.
	work := int64(len(gold))*duplicateBytes + int64(len(duplicates))*goldBytes
	if work > 64<<20 || int64(len(gold))*int64(len(duplicates)) > 100000 {
		return errors.New("evaluation duplicate verification exceeds its bounded comparison budget")
	}
	for _, duplicate := range duplicates {
		for passage := range gold {
			if LegacyContentMatches(passage, duplicate) {
				return errors.New("legacy evaluation cannot disambiguate identical or overlapping standard evidence")
			}
		}
	}
	return nil
}
