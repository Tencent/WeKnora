package retriever

import (
	"context"
	"math"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
)

// unusableEmbedder returns a fixed vector, valid or not, for every call.
type unusableEmbedder struct {
	embedding.Embedder
	vector []float32
}

func (e *unusableEmbedder) Embed(_ context.Context, _ string) ([]float32, error) {
	return e.vector, nil
}

func (e *unusableEmbedder) BatchEmbedWithPool(
	_ context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	vectors := make([][]float32, len(texts))
	for i := range texts {
		vectors[i] = e.vector
	}
	return vectors, nil
}

// countingRepository counts Save/BatchSave calls to assert nothing is written
// when a vector is rejected.
type countingRepository struct {
	saveOnlyRepository
	saves int
	batch int
}

func (r *countingRepository) Save(_ context.Context, _ *types.IndexInfo, _ map[string]any) error {
	r.saves++
	return nil
}

func (r *countingRepository) BatchSave(
	_ context.Context, _ []*types.IndexInfo, _ map[string]any,
) error {
	r.batch++
	return nil
}

func unusableVectors() []struct {
	name   string
	vector []float32
} {
	return []struct {
		name   string
		vector []float32
	}{
		{"NaN", []float32{1, float32(math.NaN())}},
		{"positive infinity", []float32{1, float32(math.Inf(1))}},
		{"negative infinity", []float32{1, float32(math.Inf(-1))}},
		{"zero norm", []float32{0, 0}},
		{"empty", nil},
	}
}

func TestIndexRejectsUnusableEmbedding(t *testing.T) {
	for _, tc := range unusableVectors() {
		t.Run(tc.name, func(t *testing.T) {
			embedder := &unusableEmbedder{vector: tc.vector}
			repo := &countingRepository{}
			service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
			err := service.Index(context.Background(), embedder, &types.IndexInfo{
				Content:  "some chunk",
				SourceID: "source-1",
				ChunkID:  "chunk-1",
			}, []types.RetrieverType{types.VectorRetrieverType})
			if err == nil {
				t.Fatalf("Index must reject %s vector", tc.name)
			}
			if repo.saves != 0 {
				t.Fatalf("Index must not save a %s vector, got %d save calls", tc.name, repo.saves)
			}
		})
	}
}

func TestBatchIndexRejectsUnusableEmbedding(t *testing.T) {
	for _, tc := range unusableVectors() {
		t.Run(tc.name, func(t *testing.T) {
			embedder := &unusableEmbedder{vector: tc.vector}
			repo := &countingRepository{}
			service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
			err := service.BatchIndex(context.Background(), embedder, []*types.IndexInfo{{
				Content:  "some chunk",
				SourceID: "source-1",
				ChunkID:  "chunk-1",
			}}, []types.RetrieverType{types.VectorRetrieverType})
			if err == nil {
				t.Fatalf("BatchIndex must reject %s vector", tc.name)
			}
			if repo.saves != 0 || repo.batch != 0 {
				t.Fatalf("BatchIndex must not save anything for %s vector, got %d saves and %d batch saves",
					tc.name, repo.saves, repo.batch)
			}
		})
	}
}

func TestIndexAcceptsUsableEmbedding(t *testing.T) {
	embedder := &unusableEmbedder{vector: []float32{1, 2}}
	repo := &countingRepository{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
	err := service.Index(context.Background(), embedder, &types.IndexInfo{
		Content:  "some chunk",
		SourceID: "source-1",
		ChunkID:  "chunk-1",
	}, []types.RetrieverType{types.VectorRetrieverType})
	if err != nil {
		t.Fatalf("Index must accept a valid vector: %v", err)
	}
	if repo.saves != 1 {
		t.Fatalf("Index must save a valid vector, got %d save calls", repo.saves)
	}
}
