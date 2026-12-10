package postgres

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestToDBVectorEmbeddingLeavesMissingVectorNull(t *testing.T) {
	row := &types.IndexInfo{SourceID: "source-1", ChunkID: "chunk-1", Content: "kept text"}
	cases := map[string]map[string]any{
		"nil params":       nil,
		"no embedding key": {"chunk_enabled": map[string]bool{}},
		"empty map":        {"embedding": map[string][]float32{}},
		"empty vector":     {"embedding": map[string][]float32{"source-1": {}}},
	}
	for name, params := range cases {
		t.Run(name, func(t *testing.T) {
			got := toDBVectorEmbedding(row, params)
			// A nil Embedding is written as NULL; a zero-value HalfVector
			// would serialize to "[]", which pgvector rejects.
			if got.Embedding != nil {
				t.Fatalf("missing vector must stay nil (NULL), got %v", got.Embedding)
			}
			if got.Dimension != 0 {
				t.Fatalf("missing vector must leave dimension 0, got %d", got.Dimension)
			}
			if got.Content != "kept text" {
				t.Fatalf("row must keep its content, got %q", got.Content)
			}
		})
	}
}

func TestToDBVectorEmbeddingStoresVectorAndDimension(t *testing.T) {
	row := &types.IndexInfo{SourceID: "source-1", ChunkID: "chunk-1", Content: "some text"}
	got := toDBVectorEmbedding(row, map[string]any{
		"embedding": map[string][]float32{"source-1": {1, 2, 3}},
	})
	if got.Embedding == nil {
		t.Fatal("a present vector must set Embedding")
	}
	if got.Dimension != 3 {
		t.Fatalf("dimension must match the vector length, got %d", got.Dimension)
	}
	value, err := got.Embedding.Value()
	if err != nil {
		t.Fatalf("stored vector must be valid for pgvector: %v", err)
	}
	if value == nil {
		t.Fatal("stored vector must not serialize to NULL")
	}
}
