package postgres

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestShiftPlaceholders(t *testing.T) {
	require.Equal(t, "WHERE dimension = $1 AND knowledge_base_id IN ($2, $3)",
		shiftPlaceholders("WHERE dimension = $2 AND knowledge_base_id IN ($3, $4)", -1))
	require.Equal(t, "WHERE x = $11", shiftPlaceholders("WHERE x = $12", -1))
}

func TestExactSearchMaxRowsFromEnv(t *testing.T) {
	t.Setenv("PG_VECTOR_EXACT_SEARCH_MAX_ROWS", "")
	require.Equal(t, 0, exactSearchMaxRowsFromEnv())
	t.Setenv("PG_VECTOR_EXACT_SEARCH_MAX_ROWS", "50000")
	require.Equal(t, 50000, exactSearchMaxRowsFromEnv())
	t.Setenv("PG_VECTOR_EXACT_SEARCH_MAX_ROWS", "-3")
	require.Equal(t, 0, exactSearchMaxRowsFromEnv())
}

// Small candidate set: one bounded count, then the vector query with the
// index-defeating `+ 0`, outside a transaction and without HNSW settings.
func TestVectorRetrieveUsesExactSearchForSmallCandidateSet(t *testing.T) {
	repo, mock := newVectorFallbackTestRepository(t)
	repo.exactSearchMaxRows = 50000
	mock.ExpectQuery(`SELECT count\(\*\) FROM \(SELECT 1 FROM embeddings WHERE dimension = \$1 .* LIMIT 50001\) AS c`).
		WithArgs(3, true).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))
	mock.ExpectQuery(`ORDER BY \(embedding::halfvec\(3\) <=> \$1::halfvec\(3\)\) \+ 0`).
		WithArgs("[1,0,0]", 3, true, 100, 1.0, 10).
		WillReturnRows(emptyFallbackVectorRows())
	_, err := repo.VectorRetrieve(context.Background(), fallbackTestParams())
	require.NoError(t, err)
}

// Above the limit the existing HNSW path runs unchanged.
func TestVectorRetrieveKeepsHNSWAboveExactLimit(t *testing.T) {
	repo, mock := newVectorFallbackTestRepository(t)
	repo.exactSearchMaxRows = 2
	mock.ExpectQuery(`SELECT count\(\*\) FROM \(SELECT 1 FROM embeddings .* LIMIT 3\) AS c`).
		WithArgs(3, true).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))
	expectVectorSettingSuccess(mock)
	expectFallbackVectorQuery(mock).WillReturnRows(emptyFallbackVectorRows())
	mock.ExpectCommit()
	_, err := repo.VectorRetrieve(context.Background(), fallbackTestParams())
	require.NoError(t, err)
}
