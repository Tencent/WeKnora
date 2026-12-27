package weaviate

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Weaviate certainty is (1 + cos) / 2; vector hits leave the driver as
// cosine similarity.
func TestParseGraphQLResponseReportsCosine(t *testing.T) {
	t.Parallel()
	items := []interface{}{
		map[string]interface{}{
			"_additional": map[string]interface{}{"id": "p1", "certainty": 0.9},
			"chunk_id":    "c1",
		},
	}
	got := parseGraphQLResponse(items, "Coll", types.MatchTypeEmbedding)
	if len(got) != 1 || got[0].Score < 0.8-1e-9 || got[0].Score > 0.8+1e-9 {
		t.Fatalf("scores = %+v, want cosine 0.8", got)
	}
}

func TestParseGraphQLResponsePreservesBM25Scores(t *testing.T) {
	t.Parallel()

	// Decode the payload as the GraphQL client does. Weaviate returns BM25
	// scores as strings, but the adapter also accepts JSON numbers.
	var items []any
	require.NoError(t, json.Unmarshal([]byte(`[
		{"chunk_id":"z-high","_additional":{"id":"p1","score":"9.205988"}},
		{"chunk_id":"a-low","_additional":{"id":"p2","score":2.5}},
		{"chunk_id":"zero","_additional":{"id":"p3","score":"0"}},
		{"chunk_id":"missing","_additional":{"id":"p4"}},
		{"chunk_id":"null","_additional":{"id":"p5","score":null}},
		{"chunk_id":"invalid","_additional":{"id":"p6","score":"invalid"}},
		{"chunk_id":"nan","_additional":{"id":"p7","score":"NaN"}},
		{"chunk_id":"infinite","_additional":{"id":"p8","score":"+Inf"}},
		{"chunk_id":"overflow","_additional":{"id":"p9","score":"1e999"}}
	]`), &items))

	results := parseGraphQLResponse(items, "Coll", types.MatchTypeKeywords)
	require.Len(t, results, 9)

	got := make([]float64, 0, len(results))
	for _, result := range results {
		got = append(got, result.Score)
	}
	assert.Equal(t, []float64{9.205988, 2.5, 0, 0, 0, 0, 0, 0, 0}, got)
}
