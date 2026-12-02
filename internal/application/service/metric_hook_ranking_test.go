package service

import (
	"math"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestEvaluationHookPreservesNonRelevantRankSlots(t *testing.T) {
	hit := &types.SearchResult{Content: "first evidence"}
	miss := &types.SearchResult{Content: "unrelated evidence"}
	for _, tc := range []struct {
		name                     string
		pids                     []int
		passages                 []string
		search, rerank           []*types.SearchResult
		precision, recall, mrr   float64
		ndcg3, ndcg10, averageAP float64
	}{
		{
			name: "miss before hit", search: []*types.SearchResult{miss, hit},
			precision: .5, recall: 1, mrr: .5, ndcg3: 1 / math.Log2(3),
			ndcg10: 1 / math.Log2(3), averageAP: .5,
		},
		{
			name: "hit outside top three", search: []*types.SearchResult{miss, miss, miss, hit},
			precision: .25, recall: 1, mrr: .25, ndcg10: 1 / math.Log2(5), averageAP: .25,
		},
		{
			name: "invalid rows do not erase rank slots", search: []*types.SearchResult{nil, {}, hit},
			precision: 1.0 / 3, recall: 1, mrr: 1.0 / 3, ndcg3: .5, ndcg10: .5, averageAP: 1.0 / 3,
		},
		{
			name: "duplicate hits retain slots", pids: []int{7, 8},
			passages:  []string{"first evidence", "second evidence"},
			search:    []*types.SearchResult{miss, hit, hit, {Content: "second evidence"}},
			precision: .5, recall: 1, mrr: .5, averageAP: .5,
			ndcg3: (1 / math.Log2(3)) / (1 + 1/math.Log2(3)),
			ndcg10: (1/math.Log2(3) + 1/math.Log2(5)) /
				(1 + 1/math.Log2(3)),
		},
		{
			name: "rerank takes precedence", search: []*types.SearchResult{hit},
			rerank: []*types.SearchResult{miss, hit}, precision: .5, recall: 1, mrr: .5,
			ndcg3: 1 / math.Log2(3), ndcg10: 1 / math.Log2(3), averageAP: .5,
		},
		{name: "all misses", search: []*types.SearchResult{miss, miss}},
		{
			name: "negative ground truth cannot collide with misses", pids: []int{-1},
			search: []*types.SearchResult{miss, hit}, precision: .5, recall: 1, mrr: .5,
			ndcg3: 1 / math.Log2(3), ndcg10: 1 / math.Log2(3), averageAP: .5,
		},
		{
			name: "missing passage ID is not a hit", pids: []int{7},
			passages: []string{"first evidence", "unrelated evidence"}, search: []*types.SearchResult{miss},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.pids == nil {
				tc.pids = []int{7}
			}
			if tc.passages == nil {
				tc.passages = []string{"first evidence"}
			}
			hook := NewHookMetric(1)
			hook.recordInit(0)
			hook.recordQaPair(0, &types.QAPair{PIDs: tc.pids, Passages: tc.passages})
			hook.recordSearchResult(0, tc.search)
			hook.recordRerankResult(0, tc.rerank)
			hook.recordFinish(0)
			result := hook.MetricResult().RetrievalMetrics
			require.InDelta(t, tc.precision, result.Precision, 1e-9, "precision")
			require.InDelta(t, tc.recall, result.Recall, 1e-9, "recall")
			require.InDelta(t, tc.mrr, result.MRR, 1e-9, "MRR")
			require.InDelta(t, tc.ndcg3, result.NDCG3, 1e-9, "NDCG3")
			require.InDelta(t, tc.ndcg10, result.NDCG10, 1e-9, "NDCG10")
			require.InDelta(t, tc.averageAP, result.MAP, 1e-9, "MAP")
		})
	}
}
