package quality

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestEffectivePolicy(t *testing.T) {
	zero := 0.0
	negative := -1.2
	k := 10
	base := Policy{Mode: retrieval.Hybrid, RerankEnabled: true, RetrievalConfig: types.RetrievalConfig{
		RerankModelID:    "model",
		EmbeddingTopK:    3,
		RerankTopK:       3,
		VectorThreshold:  0.5,
		KeywordThreshold: 0.4,
		RRFK:             60,
		RRFVectorWeight:  1,
		RRFKeywordWeight: 1,
	}}
	p := base
	ignored, err := p.Apply(
		Overrides{VectorThreshold: &zero, RerankTopK: &k, RerankThreshold: &negative},
		retrieval.Quick,
		false,
	)
	require.NoError(t, err)
	require.Equal(t, []string{"raised_recall_k"}, ignored)
	require.Equal(t, zero, p.VectorThreshold)
	require.Equal(t, negative, p.RerankThreshold)
	require.Equal(t, k, p.EmbeddingTopK)
	require.Equal(t, 0.5, base.VectorThreshold)
	_, err = p.Apply(Overrides{RerankTopK: &k}, retrieval.AgentTool, true)
	require.ErrorIs(t, err, ErrInvalid)
	_, err = p.Apply(Overrides{VectorWeight: &zero}, retrieval.Quick, false)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestDiagnoseKeepsLineageAndDoesNotInferFromSamples(t *testing.T) {
	target := &types.SearchTarget{KnowledgeBaseID: "kb"}
	e := Anchor{Document: "doc", Chunk: "c"}
	snapshot := trace.Snapshot{Coverage: "detail", Calls: []trace.Invocation{{Stages: []trace.Stage{
		{Kind: "vector", Nodes: []trace.Node{{ID: 1, Evidence: trace.Evidence{Document: "doc", Chunk: "c"}, Out: 1}}},
		{Kind: "rerank", Nodes: []trace.Node{{ID: 2, Parents: []int{1}, Reason: "threshold"}}},
	}}}}
	d := Diagnose(snapshot, target, e)
	require.Equal(t, "dropped", d.Status)
	require.Equal(t, []int{1, 2}, d.Path)
	require.Equal(t, "not_returned", Diagnose(snapshot, target, Anchor{Document: "other"}).Status)
	snapshot.Partial = true
	require.Equal(t, "unknown", Diagnose(snapshot, target, e).Status)
	target.KnowledgeIDs = []string{"other"}
	require.Equal(t, "out_of_scope", Diagnose(snapshot, target, e).Status)
}
