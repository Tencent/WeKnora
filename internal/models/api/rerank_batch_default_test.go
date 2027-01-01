package api

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A rerank vendor that declares no per-request ceiling must not send the
// whole candidate set in one request (Tencent/WeKnora#3559). The shared
// SplitBatches keeps its "no limits means one batch" contract for callers
// that own their limits (see TestSplitBatchesNoLimitsKeepsOneRequest); the
// conservative cap lives in the rerank layer that owns the vendor fact.
func TestRerankBatchLimitsAppliesConservativeDefault(t *testing.T) {
	limits := RerankSettings{}.BatchLimits()
	assert.Equal(t, DefaultRerankMaxDocuments, limits.MaxItems)
	assert.Equal(t, 0, limits.MaxItemRunes)
	assert.Equal(t, 0, limits.MaxTotalRunes)
}

func TestRerankBatchLimitsKeepsDeclaredCeilings(t *testing.T) {
	limits := RerankSettings{MaxDocuments: 60, MaxRequestChars: 2000}.BatchLimits()
	assert.Equal(t, 60, limits.MaxItems)
	assert.Equal(t, 2000, limits.MaxTotalRunes)
}

// A rune budget alone still splits; the item-count default only fills the
// gap when neither ceiling is declared.
func TestRerankBatchLimitsKeepsRuneBudgetAlone(t *testing.T) {
	limits := RerankSettings{MaxRequestChars: 2000}.BatchLimits()
	assert.Equal(t, 0, limits.MaxItems)
	assert.Equal(t, 2000, limits.MaxTotalRunes)
}
