package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestEvaluationCorpusUsesOnlyExistingPassages(t *testing.T) {
	for _, tc := range []struct {
		name     string
		pids     []int
		passages []string
		want     []string
	}{
		{
			name: "sparse IDs", pids: []int{1000000, 7}, passages: []string{"later", "earlier"},
			want: []string{"earlier", "later"},
		},
		{name: "negative ID", pids: []int{-1}, passages: []string{"evidence"}, want: []string{"evidence"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			passages, err := getPassageList([]*types.QAPair{{PIDs: tc.pids, Passages: tc.passages}})
			require.NoError(t, err)
			require.Len(t, passages, len(tc.want))
			require.Equal(t, tc.want, passages)
		})
	}
}

func TestEvaluationCorpusValidatesBeforeIndexing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		pairs []*types.QAPair
		error string
	}{
		{name: "nil pair", pairs: []*types.QAPair{nil}, error: "nil QA pair"},
		{
			name: "missing text", pairs: []*types.QAPair{{QID: 4, PIDs: []int{7}}},
			error: "question 4 has mismatched",
		},
		{
			name: "missing ID", pairs: []*types.QAPair{{QID: 5, Passages: []string{"text"}}},
			error: "question 5 has mismatched",
		},
		{
			name: "conflicting ID", pairs: []*types.QAPair{
				{PIDs: []int{7}, Passages: []string{"first"}}, {PIDs: []int{7}, Passages: []string{"second"}},
			}, error: "conflicting texts",
		},
		{name: "empty corpus", error: "corpus is empty"},
		{name: "blank text", pairs: []*types.QAPair{{PIDs: []int{7}, Passages: []string{" \n "}}}, error: "is empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			passages, err := getPassageList(tc.pairs)
			require.ErrorContains(t, err, tc.error)
			require.Nil(t, passages)
		})
	}
}

func TestEvaluationCorpusKeepsIDsAndTextsUnchanged(t *testing.T) {
	maxID := int(^uint(0) >> 1)
	pairs := []*types.QAPair{
		{PIDs: []int{maxID, 7}, Passages: []string{"large ID", " original text "}},
		{PIDs: []int{7}, Passages: []string{" original text "}},
	}
	for range 20 {
		passages, err := getPassageList(pairs)
		require.NoError(t, err)
		require.Equal(t, []string{" original text ", "large ID"}, passages)
		require.Equal(t, []int{maxID, 7}, pairs[0].PIDs)
		require.Equal(t, []string{"large ID", " original text "}, pairs[0].Passages)
	}
}
