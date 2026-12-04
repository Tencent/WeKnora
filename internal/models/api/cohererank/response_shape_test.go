package cohererank

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/stretchr/testify/require"
)

// A 200 containing a different JSON document must not become a successful
// empty ranking: callers retain the original candidates only on an error.
func TestRejectsResponsesWithoutAResultsArray(t *testing.T) {
	for name, payload := range map[string]string{
		"null response":  `null`,
		"empty object":   `{}`,
		"error object":   `{"error":{"message":"model is not loaded"}}`,
		"wrong envelope": `{"data":[]}`,
		"null results":   `{"results":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			server, _, _ := serve(t, payload)
			defer server.Close()
			c := newClient(t, server.URL, api.RerankSettings{})

			got, err := c.Rerank(context.Background(), "q", []string{"original candidate"})
			require.ErrorContains(t, err, "results")
			require.Nil(t, got)
		})
	}
}

func TestAcceptsExplicitlyEmptyResultsArrays(t *testing.T) {
	for _, payload := range []string{`{"results":[]}`, ` [] `} {
		t.Run(payload, func(t *testing.T) {
			server, _, _ := serve(t, payload)
			defer server.Close()
			c := newClient(t, server.URL, api.RerankSettings{})

			got, err := c.Rerank(context.Background(), "q", []string{"d"})
			require.NoError(t, err)
			require.Empty(t, got)
		})
	}
}

func TestRejectsIncompleteOrDuplicateResultRows(t *testing.T) {
	for name, payload := range map[string]string{
		"null row":                   `{"results":[null]}`,
		"empty row":                  `{"results":[{}]}`,
		"missing index":              `{"results":[{"score":0.5}]}`,
		"null index":                 `{"results":[{"index":null,"score":0.5}]}`,
		"missing score":              `{"results":[{"index":0}]}`,
		"null score":                 `{"results":[{"index":0,"relevance_score":null,"score":null}]}`,
		"invalid row after valid":    `{"results":[{"index":1,"score":0.9},{"index":0}]}`,
		"duplicate index":            `{"results":[{"index":0,"score":0.9},{"index":0,"score":0.5}]}`,
		"bare array missing fields":  `[{}]`,
		"bare array duplicate index": `[{"index":0,"score":0.9},{"index":0,"score":0.5}]`,
	} {
		t.Run(name, func(t *testing.T) {
			server, _, _ := serve(t, payload)
			defer server.Close()
			got, err := newClient(t, server.URL, api.RerankSettings{}).
				Rerank(context.Background(), "q", []string{"d0", "d1"})
			require.Error(t, err)
			require.Nil(t, got, "never retain a partially valid ranking")
		})
	}
}

func TestPreservesExplicitZeroAndNegativeScores(t *testing.T) {
	server, _, _ := serve(t, `{"results":[{"index":0,"relevance_score":0,"score":0.9},{"index":1,"score":-2.5}]}`)
	defer server.Close()
	got, err := newClient(t, server.URL, api.RerankSettings{}).
		Rerank(context.Background(), "q", []string{"d0", "d1"})
	require.NoError(t, err)
	require.Equal(t, []api.RerankResult{{Index: 0, Score: 0}, {Index: 1, Score: -2.5}}, got)
}
