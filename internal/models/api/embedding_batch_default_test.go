package api

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// An embedding vendor that declares no per-request ceiling must not send
// the whole input set in one request. The shared SplitBatches keeps its
// "no limits means one batch" contract for callers that own their limits
// (see TestSplitBatchesNoLimitsKeepsOneRequest); the conservative cap lives
// in the embedding layer that owns the vendor fact.
func TestEmbeddingBatchLimitsAppliesConservativeDefault(t *testing.T) {
	limits := EmbeddingsSettings{}.BatchLimits()
	assert.Equal(t, DefaultEmbeddingMaxBatchSize, limits.MaxItems)
	assert.Equal(t, 0, limits.MaxItemRunes)
	assert.Equal(t, 0, limits.MaxTotalRunes)
}

func TestEmbeddingBatchLimitsKeepsDeclaredCeiling(t *testing.T) {
	limits := EmbeddingsSettings{MaxBatchSize: 20, MaxInputChars: 5000}.BatchLimits()
	assert.Equal(t, 20, limits.MaxItems)
	assert.Equal(t, 5000, limits.MaxItemRunes)
}

// A per-item rune cap alone still needs the item-count default: it only
// rejects a single over-long item, it never splits a large input set into
// multiple requests.
func TestEmbeddingBatchLimitsKeepsItemCapAlone(t *testing.T) {
	limits := EmbeddingsSettings{MaxInputChars: 5000}.BatchLimits()
	assert.Equal(t, DefaultEmbeddingMaxBatchSize, limits.MaxItems)
	assert.Equal(t, 5000, limits.MaxItemRunes)
}
