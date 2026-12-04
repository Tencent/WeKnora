package retriever

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type singleIndexEmbedder struct {
	embedding.Embedder
	calls int
}

func (e *singleIndexEmbedder) Embed(context.Context, string) ([]float32, error) {
	e.calls++
	return []float32{1, 0, 0}, nil
}

type singleIndexRepository struct {
	interfaces.RetrieveEngineRepository
	row    *types.IndexInfo
	params map[string]any
}

func (r *singleIndexRepository) Save(_ context.Context, row *types.IndexInfo, params map[string]any) error {
	r.row, r.params = row, params
	return nil
}

func TestSingleIndexRespectsEmbeddingScope(t *testing.T) {
	for _, item := range []struct {
		name       string
		retrievers []types.RetrieverType
		calls      int
	}{
		{"keyword", []types.RetrieverType{types.KeywordsRetrieverType}, 0},
		{"vector", []types.RetrieverType{types.VectorRetrieverType}, 1},
		{"hybrid", []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType}, 1},
	} {
		t.Run(item.name, func(t *testing.T) {
			repo := &singleIndexRepository{}
			embedder := &singleIndexEmbedder{}
			engine := NewKVHybridRetrieveEngine(repo, types.PostgresRetrieverEngineType)
			row := &types.IndexInfo{SourceID: "source", Content: "00123 | rate 12.50%", IsEnabled: true}
			require.NoError(t, engine.Index(context.Background(), embedder, row, item.retrievers))
			require.Same(t, row, repo.row, "preserve source identity and content")
			require.Equal(t, item.calls, embedder.calls)
			if item.calls == 0 {
				require.NotContains(t, repo.params, "embedding", "absence selects SQL NULL; an empty map is invalid")
			} else {
				require.Equal(t, map[string][]float32{"source": {1, 0, 0}}, repo.params["embedding"])
			}
		})
	}
}
