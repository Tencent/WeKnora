package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestKnowledgeValidityScopeAndBoundaries(t *testing.T) {
	ctx := context.Background()
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db)
	at := time.Date(2026, 12, 30, 14, 0, 0, 0, time.UTC)
	startsAt := at.In(time.FixedZone("UTC+8", 8*60*60))
	future := at.Add(time.Minute)
	insert := func(tenant uint64, kb string, validity types.KnowledgeValidity) string {
		id := insertKnowledgeInKB(t, db, tenant, kb, types.ParseStatusCompleted)
		require.NoError(t, repo.UpdateKnowledgeColumns(ctx, id, map[string]interface{}{
			"valid_from": validity.ValidFrom, "valid_until": validity.ValidUntil,
		}))
		return id
	}
	legacy := insert(1, "kb", types.KnowledgeValidity{})
	active := insert(1, "kb", types.KnowledgeValidity{ValidFrom: &startsAt, ValidUntil: &future})
	expired := insert(1, "kb", types.KnowledgeValidity{ValidUntil: &startsAt})
	scheduled := insert(1, "kb", types.KnowledgeValidity{ValidFrom: &future})
	otherTenant := insert(2, "kb", types.KnowledgeValidity{ValidUntil: &startsAt})
	insert(1, "other-kb", types.KnowledgeValidity{ValidUntil: &startsAt})

	inactive, err := repo.ListInactiveKnowledgeIDs(ctx, 1, []string{"kb"}, nil, at)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{expired, scheduled}, inactive)
	inactive, err = repo.ListInactiveKnowledgeIDs(ctx, 1, []string{"kb"}, []string{active, expired, otherTenant}, at)
	require.NoError(t, err)
	require.Equal(t, []string{expired}, inactive)

	rows, total, err := repo.ListPagedKnowledgeByKnowledgeBaseID(ctx, 1, "kb", &types.Pagination{Page: 1, PageSize: 10},
		types.KnowledgeListFilter{ValidAt: at})
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.ElementsMatch(t, []string{legacy, active}, []string{rows[0].ID, rows[1].ID})

	// The same query advances the window without modifying or reindexing any document.
	inactive, err = repo.ListInactiveKnowledgeIDs(ctx, 1, []string{"kb"}, nil, future)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{expired, active}, inactive)
}

func TestKnowledgeBackgroundSaveKeepsEditedValidity(t *testing.T) {
	ctx := context.Background()
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db)
	id := insertKnowledgeInKB(t, db, 1, "kb", types.ParseStatusCompleted)
	stale, err := repo.GetKnowledgeByID(ctx, 1, id)
	require.NoError(t, err)
	until := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	require.NoError(t, repo.UpdateKnowledgeColumns(ctx, id, map[string]interface{}{"valid_until": until}))

	stale.Description = "A new summary"
	require.NoError(t, repo.UpdateKnowledge(ctx, stale))
	row, err := repo.GetKnowledgeByID(ctx, 1, id)
	require.NoError(t, err)
	require.Equal(t, "A new summary", row.Description)
	require.NotNil(t, row.ValidUntil)
	require.True(t, row.ValidUntil.Equal(until))

	require.NoError(t, repo.UpdateKnowledgeColumns(ctx, id, map[string]interface{}{"valid_until": nil}))
	row, err = repo.GetKnowledgeByID(ctx, 1, id)
	require.NoError(t, err)
	require.Nil(t, row.ValidUntil)
}
