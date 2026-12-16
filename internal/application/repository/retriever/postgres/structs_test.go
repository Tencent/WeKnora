package postgres

import (
	"context"
	"database/sql/driver"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestToDBVectorEmbeddingWithoutVectors(t *testing.T) {
	indexInfo := &types.IndexInfo{
		SourceID:        "s1",
		SourceType:      0,
		ChunkID:         "c1",
		KnowledgeID:     "k1",
		KnowledgeBaseID: "kb1",
		Content:         "x",
		IsEnabled:       true,
	}

	// Keyword-only workspaces go through the hybrid indexer's no-embedding
	// path, which passes no embedding params at all.
	row := toDBVectorEmbedding(indexInfo, nil)
	require.Nil(t, row.Embedding)
	require.Equal(t, 0, row.Dimension)
	require.True(t, row.IsEnabled)

	row = toDBVectorEmbedding(indexInfo, map[string]any{})
	require.Nil(t, row.Embedding)
	require.Equal(t, 0, row.Dimension)

	// The embedding params can carry no vector for this source (single Index()
	// on a keyword-only workspace still sends an empty embedding map).
	row = toDBVectorEmbedding(indexInfo, map[string]any{
		"embedding": map[string][]float32{},
	})
	require.Nil(t, row.Embedding)
	require.Equal(t, 0, row.Dimension)

	row = toDBVectorEmbedding(indexInfo, map[string]any{
		"embedding": map[string][]float32{"other": {0.1, 0.2}},
	})
	require.Nil(t, row.Embedding)
	require.Equal(t, 0, row.Dimension)

	// An empty vector must not turn into an empty halfvec either.
	row = toDBVectorEmbedding(indexInfo, map[string]any{
		"embedding": map[string][]float32{"s1": {}},
	})
	require.Nil(t, row.Embedding)
	require.Equal(t, 0, row.Dimension)
}

func TestToDBVectorEmbeddingWithVector(t *testing.T) {
	row := toDBVectorEmbedding(&types.IndexInfo{SourceID: "s1", Content: "x"}, map[string]any{
		"embedding": map[string][]float32{"s1": {0.25, -0.5, 1}},
	})
	require.NotNil(t, row.Embedding)
	require.Equal(t, pgvector.NewHalfVector([]float32{0.25, -0.5, 1}), *row.Embedding)
	require.Equal(t, 3, row.Dimension)
}

// nilArg matches a NULL bind value.
type nilArg struct{}

func (nilArg) Match(v driver.Value) bool { return v == nil }

// A keyword-only workspace has no embedding params; the write must bind NULL
// with dimension 0 instead of an empty halfvec, which PostgreSQL rejects
// (SQLSTATE 22000), and must not schedule an HNSW build.
func TestBatchSaveWithoutEmbeddingsStoresNullVector(t *testing.T) {
	t.Setenv("AUTO_MIGRATE", "true")
	repo, mock := newHNSWTestRepo(t)
	wait := recordBuilds(repo)
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO "embeddings"`).
		WithArgs(
			sqlmock.AnyArg(), sqlmock.AnyArg(), // created_at, updated_at
			"s1", 0, "c1", "k1", "kb1", "", "x", // source_id..content
			0, nilArg{}, true, // dimension, embedding, is_enabled
		).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	mock.ExpectCommit()

	err := repo.BatchSave(context.Background(),
		[]*types.IndexInfo{{
			SourceID: "s1", ChunkID: "c1", KnowledgeID: "k1",
			KnowledgeBaseID: "kb1", Content: "x", IsEnabled: true,
		}},
		nil)

	require.NoError(t, err)
	require.Empty(t, wait(t, 0))
	require.NoError(t, mock.ExpectationsWereMet())
}
