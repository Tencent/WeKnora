package metric

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestUpstreamV091MetricBaseline(t *testing.T) {
	duplicate := &types.MetricInput{RetrievalGT: [][]int{{1}}, RetrievalIDs: []int{1, 1, 1}}
	partial := &types.MetricInput{RetrievalGT: [][]int{{1, 2, 3}}, RetrievalIDs: []int{1}}
	recall := NewRecallMetric().Compute(duplicate)
	ndcgDuplicate := NewNDCGMetric(3).Compute(duplicate)
	mapPartial := NewMAPMetric().Compute(partial)
	ndcgPartial := NewNDCGMetric(3).Compute(partial)
	t.Logf("recall_duplicate=%0.9f ndcg_duplicate=%0.9f map_partial=%0.9f ndcg_partial=%0.9f",
		recall, ndcgDuplicate, mapPartial, ndcgPartial)
	require.InDelta(t, 1, recall, 1e-9)
	require.InDelta(t, 1, ndcgDuplicate, 1e-9)
	require.InDelta(t, 1.0/3, mapPartial, 1e-9)
	require.InDelta(t, 0.46927872602275644, ndcgPartial, 1e-9)
}
