package quality

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/retrieval/trace"
)

func TestQualityAtKPreservesUnrelatedAndRepeatedRows(t *testing.T) {
	c := trace.Evidence{Document: "C"}
	rows := Ranking{{{Document: "A"}}, {{Document: "B"}}, {c}, {c}}
	spec := Spec{
		Assert: Assertion{Match: "all_groups"},
		Expect: Expectation{Evidence: EvidenceSet{All: []Group{{Any: []Anchor{{Document: "C"}}}}}},
	}
	require.False(t, scoreAt(spec, rows, 2).Hit)
	score := scoreAt(spec, rows, 3)
	require.Equal(t, 1., score.Recall)
	require.Equal(t, 1./3, score.RR)
	require.Equal(t, 0.5, score.NDCG)
	require.Equal(t, 0.5, scoreAt(spec, rows, 4).NDCG)
	spec.Expect.Evidence.All = append(spec.Expect.Evidence.All, Group{Any: []Anchor{{Document: "D"}}})
	require.Less(t, scoreAt(spec, rows, 4).NDCG, .5)
	rows[2] = append(rows[2], trace.Evidence{Document: "D"})
	require.Equal(t, 1., scoreAt(spec, rows, 3).Recall)
	require.Less(t, scoreAt(spec, rows, 3).NDCG, .5)
}

func TestMergedDuplicateCannotEarnAnotherRankingGain(t *testing.T) {
	spec := Spec{Assert: Assertion{Match: "all_groups"}, Expect: Expectation{Evidence: EvidenceSet{All: []Group{
		{Any: []Anchor{{Document: "C"}}}, {Any: []Anchor{{Document: "D"}}},
	}}}}
	merged := []trace.Evidence{{Document: "C"}, {Document: "D"}}
	once := scoreAt(spec, Ranking{merged}, 2)
	twice := scoreAt(spec, Ranking{merged, merged}, 2)
	require.Equal(t, 1.0, twice.Recall)
	require.Equal(t, once.NDCG, twice.NDCG)
}
