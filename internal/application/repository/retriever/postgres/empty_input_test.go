package postgres

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestPgRepositoryEmptyInputsDoNotQueryDatabase(t *testing.T) {
	ctx := context.Background()

	t.Run("BatchSave_empty_or_nil_entries", func(t *testing.T) {
		repo, _ := newKeywordTestRepository(t)
		require.NoError(t, repo.BatchSave(ctx, nil, nil))
		require.NoError(t, repo.BatchSave(ctx, []*types.IndexInfo{}, nil))
		require.NoError(t, repo.BatchSave(ctx, []*types.IndexInfo{nil}, nil))
	})

	t.Run("DeleteByChunkIDList_empty", func(t *testing.T) {
		repo, _ := newKeywordTestRepository(t)
		require.NoError(t, repo.DeleteByChunkIDList(ctx, nil, 768, ""))
		require.NoError(t, repo.DeleteByChunkIDList(ctx, []string{}, 768, ""))
	})

	t.Run("DeleteByKnowledgeIDList_empty", func(t *testing.T) {
		repo, _ := newKeywordTestRepository(t)
		require.NoError(t, repo.DeleteByKnowledgeIDList(ctx, nil, 768, ""))
		require.NoError(t, repo.DeleteByKnowledgeIDList(ctx, []string{}, 768, ""))
	})

	t.Run("KeywordsRetrieve_blank_query", func(t *testing.T) {
		repo, _ := newKeywordTestRepository(t)
		res, err := repo.KeywordsRetrieve(ctx, types.RetrieveParams{Query: "   ", TopK: 5})
		require.NoError(t, err)
		require.Nil(t, res)
	})

	t.Run("VectorRetrieve_empty_embedding", func(t *testing.T) {
		repo, _ := newKeywordTestRepository(t)
		res, err := repo.VectorRetrieve(ctx, types.RetrieveParams{TopK: 5})
		require.NoError(t, err)
		require.Nil(t, res)
	})
}
