package service

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEvaluationDatasetDuplicateDistractorComparisonBudget(t *testing.T) {
	for _, kind := range []string{"bytes", "comparisons"} {
		t.Run(kind, func(t *testing.T) {
			bundle := datasetLibraryBundle()
			groups, gold, width := 24, 24, 64<<10
			if kind == "comparisons" {
				groups, gold, width = 500, 300, 8
			}
			for i := range groups {
				text := strings.Repeat("d", width) + strconv.Itoa(i)
				addDuplicateCorpusPassage(bundle, "duplicate-a-"+strconv.Itoa(i), text)
				addDuplicateCorpusPassage(bundle, "duplicate-b-"+strconv.Itoa(i), text)
			}
			for i := range gold {
				id := "standard-" + strconv.Itoa(i)
				addDuplicateCorpusPassage(bundle, id, strings.Repeat("g", width)+strconv.Itoa(i))
				bundle.Questions[0].RelevantPassageIDs = append(bundle.Questions[0].RelevantPassageIDs, id)
			}
			require.NoError(t, bundle.Validate())
			_, err := legacyDatasetPairs(bundle)
			require.ErrorContains(t, err, "budget", "reject excessive comparison work before any model or KB operation")
		})
	}
}
