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
	calls  int
}

func (e *unusableEmbedder) Embed(_ context.Context, _ string) ([]float32, error) {
	return e.vector, nil
}

func (e *unusableEmbedder) BatchEmbedWithPool(
	_ context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	e.calls++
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

func TestBatchIndexSkipsUnusableEmbeddingsAndSavesTheRest(t *testing.T) {
	for _, tc := range unusableVectors() {
		t.Run(tc.name, func(t *testing.T) {
			// One good row plus one bad row: the bad row is skipped, the
			// good one is still saved, and no error propagates.
			embedder := &mixedEmbedder{bad: tc.vector, good: []float32{1, 2}}
			repo := &countingRepository{}
			service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
			err := service.BatchIndex(context.Background(), embedder, []*types.IndexInfo{
				{Content: "good chunk", SourceID: "source-good", ChunkID: "chunk-good"},
				{Content: "bad chunk", SourceID: "source-bad", ChunkID: "chunk-bad"},
			}, []types.RetrieverType{types.VectorRetrieverType})
			if err != nil {
				t.Fatalf("BatchIndex must skip a %s vector, not fail: %v", tc.name, err)
			}
			if repo.batch != 1 {
				t.Fatalf("BatchIndex must save the good row alongside a %s row, got %d batch saves",
					tc.name, repo.batch)
			}
			if embedder.calls != 2 {
				t.Fatalf("BatchIndex must retry the window once before skipping a %s row, got %d embed calls",
					tc.name, embedder.calls)
			}
		})
	}
}

func TestBatchIndexFailsWhenEveryVectorInTheWindowIsUnusable(t *testing.T) {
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
				t.Fatalf("BatchIndex must fail when the only vector is %s", tc.name)
			}
			if repo.saves != 0 || repo.batch != 0 {
				t.Fatalf("BatchIndex must not save a %s vector, got %d saves and %d batch saves",
					tc.name, repo.saves, repo.batch)
			}
			if embedder.calls != 2 {
				t.Fatalf("BatchIndex must retry the window once before failing on %s, got %d embed calls",
					tc.name, embedder.calls)
			}
		})
	}
}

// mixedEmbedder returns a good vector for the first input and the scripted
// bad one for the rest, so a batch has both usable and unusable rows.
type mixedEmbedder struct {
	embedding.Embedder
	bad   []float32
	good  []float32
	calls int
}

func (e *mixedEmbedder) Embed(_ context.Context, _ string) ([]float32, error) {
	return e.good, nil
}

func (e *mixedEmbedder) BatchEmbedWithPool(
	_ context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	e.calls++
	vectors := make([][]float32, len(texts))
	for i := range texts {
		if i == 0 {
			vectors[i] = e.good
			continue
		}
		vectors[i] = e.bad
	}
	return vectors, nil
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

// vectorlessRepository supports saving a row without a vector, like the
// Postgres, SQLite, OpenSearch, and Elasticsearch v8 stores, and records what
// BatchIndex asked it to write.
type vectorlessRepository struct {
	saveOnlyRepository
	calls   int
	rows    []*types.IndexInfo
	vectors map[string][]float32
}

func (r *vectorlessRepository) SupportsVectorlessIndex() bool { return true }

func (r *vectorlessRepository) BatchSave(
	_ context.Context, rows []*types.IndexInfo, params map[string]any,
) error {
	r.calls++
	r.rows = append(r.rows, rows...)
	if r.vectors == nil {
		r.vectors = make(map[string][]float32)
	}
	if vectors, ok := params["embedding"].(map[string][]float32); ok {
		for sourceID, vector := range vectors {
			r.vectors[sourceID] = vector
		}
	}
	return nil
}

// nonVectorlessRepository advertises the optional capability but declines it,
// matching stores that cannot keep a chunk without a vector.
type nonVectorlessRepository struct {
	countingRepository
}

func (r *nonVectorlessRepository) SupportsVectorlessIndex() bool { return false }

// sequenceEmbedder returns one scripted reply per call and repeats the last
// reply once the script runs out, so a test can make a retry recover.
type sequenceEmbedder struct {
	embedding.Embedder
	calls   int
	replies [][][]float32
}

func (e *sequenceEmbedder) BatchEmbedWithPool(
	_ context.Context, _ embedding.Embedder, _ []string,
) ([][]float32, error) {
	reply := e.replies[min(e.calls, len(e.replies)-1)]
	e.calls++
	return reply, nil
}

func TestBatchIndexRetriesWindowBeforeSkipping(t *testing.T) {
	// The first reply contains an all-zero vector; the retried window is
	// healthy, so every row is saved with its vector and none is dropped.
	embedder := &sequenceEmbedder{replies: [][][]float32{
		{{0, 0}, {3, 4}},
		{{1, 2}, {3, 4}},
	}}
	repo := &vectorlessRepository{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
	err := service.BatchIndex(context.Background(), embedder, []*types.IndexInfo{
		{Content: "first chunk", SourceID: "source-1", ChunkID: "chunk-1"},
		{Content: "second chunk", SourceID: "source-2", ChunkID: "chunk-2"},
	}, []types.RetrieverType{types.VectorRetrieverType})
	if err != nil {
		t.Fatalf("BatchIndex must recover from a one-off bad reply: %v", err)
	}
	if embedder.calls != 2 {
		t.Fatalf("BatchIndex must embed the window a second time, got %d calls", embedder.calls)
	}
	if repo.calls != 1 || len(repo.rows) != 2 {
		t.Fatalf("BatchIndex must save both rows once, got %d saves of %d rows", repo.calls, len(repo.rows))
	}
	if len(repo.vectors) != 2 {
		t.Fatalf("every row must carry its retried vector, got %d vectors", len(repo.vectors))
	}
	if got := repo.vectors["source-1"]; len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("source-1 must carry its retried vector, got %v", got)
	}
}

func TestBatchIndexSavesRowWithoutVectorWhenStoreSupportsIt(t *testing.T) {
	for _, tc := range unusableVectors() {
		t.Run(tc.name, func(t *testing.T) {
			// The retry still returns the unusable vector for the second row;
			// the store keeps that row with its text and no vector so keyword
			// retrieval can still find it.
			embedder := &mixedEmbedder{bad: tc.vector, good: []float32{1, 2}}
			repo := &vectorlessRepository{}
			service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
			err := service.BatchIndex(context.Background(), embedder, []*types.IndexInfo{
				{Content: "good chunk", SourceID: "source-good", ChunkID: "chunk-good"},
				{Content: "bad chunk", SourceID: "source-bad", ChunkID: "chunk-bad"},
			}, []types.RetrieverType{types.VectorRetrieverType})
			if err != nil {
				t.Fatalf("BatchIndex must keep a %s row as keyword-only, not fail: %v", tc.name, err)
			}
			if embedder.calls != 2 {
				t.Fatalf("BatchIndex must retry the window once, got %d calls", embedder.calls)
			}
			if repo.calls != 1 || len(repo.rows) != 2 {
				t.Fatalf("BatchIndex must save both rows, got %d saves of %d rows", repo.calls, len(repo.rows))
			}
			if _, ok := repo.vectors["source-bad"]; ok {
				t.Fatalf("source-bad must be saved without a vector, got %v", repo.vectors["source-bad"])
			}
			if got := repo.vectors["source-good"]; len(got) != 2 || got[0] != 1 || got[1] != 2 {
				t.Fatalf("source-good must keep its vector, got %v", got)
			}
		})
	}
}

func TestBatchIndexSavesWholeWindowWithoutVectorsWhenStoreSupportsIt(t *testing.T) {
	for _, tc := range unusableVectors() {
		t.Run(tc.name, func(t *testing.T) {
			// Nothing in the window has a usable vector even after the retry;
			// a store that supports vectorless rows still keeps every chunk.
			embedder := &unusableEmbedder{vector: tc.vector}
			repo := &vectorlessRepository{}
			service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
			err := service.BatchIndex(context.Background(), embedder, []*types.IndexInfo{
				{Content: "some chunk", SourceID: "source-1", ChunkID: "chunk-1"},
			}, []types.RetrieverType{types.VectorRetrieverType})
			if err != nil {
				t.Fatalf("BatchIndex must keep a %s row as keyword-only, not fail: %v", tc.name, err)
			}
			if embedder.calls != 2 {
				t.Fatalf("BatchIndex must retry the window once, got %d calls", embedder.calls)
			}
			if repo.calls != 1 || len(repo.rows) != 1 {
				t.Fatalf("BatchIndex must save the row, got %d saves of %d rows", repo.calls, len(repo.rows))
			}
			if len(repo.vectors) != 0 {
				t.Fatalf("BatchIndex must not attach a %s vector, got %v", tc.name, repo.vectors)
			}
		})
	}
}

func TestBatchIndexSkipsWhenStoreDeclinesVectorlessRows(t *testing.T) {
	embedder := &mixedEmbedder{bad: []float32{0, 0}, good: []float32{1, 2}}
	repo := &nonVectorlessRepository{}
	service := &KeywordsVectorHybridRetrieveEngineService{indexRepository: repo}
	err := service.BatchIndex(context.Background(), embedder, []*types.IndexInfo{
		{Content: "good chunk", SourceID: "source-good", ChunkID: "chunk-good"},
		{Content: "bad chunk", SourceID: "source-bad", ChunkID: "chunk-bad"},
	}, []types.RetrieverType{types.VectorRetrieverType})
	if err != nil {
		t.Fatalf("BatchIndex must keep skipping on a store without vectorless support: %v", err)
	}
	if repo.batch != 1 || embedder.calls != 2 {
		t.Fatalf("got %d saves and %d embed calls, want 1 and 2", repo.batch, embedder.calls)
	}
}
