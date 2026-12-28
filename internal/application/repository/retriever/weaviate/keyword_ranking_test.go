package weaviate

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	sdk "github.com/weaviate/weaviate-go-client/v5/weaviate"
)

// A tenant can retain embeddings with different dimensions after a model
// change. Each BM25 page is locally ranked, but the global TopK must choose
// the highest-scoring hit across all of those pages rather than list order.
func TestKeywordsRetrieveRanksResultsAcrossCollections(t *testing.T) {
	scores := map[string]struct {
		chunkID string
		score   string
	}{
		"Weknora_embeddings_1024": {chunkID: "lower-score", score: "2.5"},
		"Weknora_embeddings_1536": {chunkID: "highest-score", score: "9.25"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/meta":
			_, _ = w.Write([]byte(`{"version":"1.37.3"}`))
		case "/v1/schema":
			_, _ = w.Write([]byte(`{"classes":[{"class":"Weknora_embeddings_1024"},{"class":"Weknora_embeddings_1536"}]}`))
		case "/v1/graphql":
			var request struct {
				Query string `json:"query"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
			for collection, hit := range scores {
				if !strings.Contains(request.Query, collection+" (") {
					continue
				}
				require.Contains(t, request.Query, "limit: 1")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": map[string]any{"Get": map[string]any{collection: []any{
						map[string]any{
							"chunk_id": hit.chunkID,
							"_additional": map[string]any{
								"id":    "00000000-0000-0000-0000-000000000001",
								"score": hit.score,
							},
						},
					}}},
				})
				return
			}
			t.Errorf("unexpected GraphQL query: %s", request.Query)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := sdk.NewClient(sdk.Config{
		Scheme: "http", Host: strings.TrimPrefix(server.URL, "http://"),
	})
	require.NoError(t, err)
	repo := &weaviateRepository{client: client, collectionBaseName: "Weknora_embeddings"}

	results, err := repo.KeywordsRetrieve(context.Background(), types.RetrieveParams{
		Query: "invoice total", TopK: 1,
	})

	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Len(t, results[0].Results, 1)
	require.Equal(t, "highest-score", results[0].Results[0].ChunkID)
	require.Equal(t, 9.25, results[0].Results[0].Score)
}
