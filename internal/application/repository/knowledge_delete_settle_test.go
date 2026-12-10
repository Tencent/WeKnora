package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// softDeletedRow reads a row through the unscoped handle: a removed row is
// invisible to the default scope, which is why the settlement has to happen in
// the statement that removes it.
func softDeletedRow(t *testing.T, db *gorm.DB, id string) *types.Knowledge {
	t.Helper()
	var row types.Knowledge
	require.NoError(t, db.Unscoped().First(&row, "id = ?", id).Error)
	return &row
}

// A row claimed for deletion is the one kind that needs a terminal status: it
// sits in the invisible 'deleting' state, and every other settlement path only
// reaches rows that are still visible. The soft delete is therefore the last
// chance to record what happened, and it must do it without a second statement.
func TestDeleteKnowledgeListReportingSettlesClaimedRow(t *testing.T) {
	ctx := context.Background()
	// error_message starts at the claim's own text so the assertion proves the
	// settlement replaced it instead of merely leaving the column untouched.
	claimed := &types.Knowledge{
		ID: "kn-claimed", TenantID: 8, KnowledgeBaseID: "kb-1", Type: "file",
		ParseStatus: types.ParseStatusDeleting, EnableStatus: "enabled",
		ErrorMessage: "delete started",
	}
	db, repo := chargeFixture(t, 8, 0, claimed)

	owned, err := repo.DeleteKnowledgeListReporting(ctx, 8, []string{"kn-claimed"})
	require.NoError(t, err)
	require.Equal(t, []string{"kn-claimed"}, owned)

	row := softDeletedRow(t, db, "kn-claimed")
	require.True(t, row.DeletedAt.Valid)
	require.Equal(t, types.ParseStatusFailed, row.ParseStatus,
		"a removed row must not stay in deleting: no other path settles a soft-deleted row")
	require.Equal(t, "deleted by user", row.ErrorMessage)
}

// The ordinary delete of a finished document removes the row; it must not
// rewrite the parse it already completed, nor store a failure reason for a
// document that parsed fine.
func TestDeleteKnowledgeListReportingKeepsCompletedStatus(t *testing.T) {
	ctx := context.Background()
	completed := &types.Knowledge{
		ID: "kn-completed", TenantID: 9, KnowledgeBaseID: "kb-1", Type: "file",
		ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
	}
	db, repo := chargeFixture(t, 9, 0, completed)

	owned, err := repo.DeleteKnowledgeListReporting(ctx, 9, []string{"kn-completed"})
	require.NoError(t, err)
	require.Equal(t, []string{"kn-completed"}, owned)

	row := softDeletedRow(t, db, "kn-completed")
	require.True(t, row.DeletedAt.Valid)
	require.Equal(t, types.ParseStatusCompleted, row.ParseStatus,
		"a row that was never claimed keeps the status it had")
	require.Empty(t, row.ErrorMessage,
		"a document that parsed fine must not be given a failure reason")
}

// One batch can hold both kinds, and the ownership arbitration must still report
// exactly the rows this call removed. The row a concurrent delete already took
// is neither settled nor reused by this call: it is simply not ours.
func TestDeleteKnowledgeListReportingSettlesOnlyClaimedRowsInBatch(t *testing.T) {
	ctx := context.Background()
	claimed := &types.Knowledge{
		ID: "kn-claimed", TenantID: 10, KnowledgeBaseID: "kb-1", Type: "file",
		ParseStatus: types.ParseStatusDeleting, EnableStatus: "enabled", StorageSize: 100,
		ErrorMessage: "delete started",
	}
	completed := &types.Knowledge{
		ID: "kn-completed", TenantID: 10, KnowledgeBaseID: "kb-1", Type: "file",
		ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", StorageSize: 50,
	}
	taken := &types.Knowledge{
		ID: "kn-taken", TenantID: 10, KnowledgeBaseID: "kb-1", Type: "file",
		ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", StorageSize: 25,
	}
	db, repo := chargeFixture(t, 10, 1000, claimed, completed, taken)
	// A concurrent delete removed kn-taken first.
	require.NoError(t, db.Where("id = ?", "kn-taken").Delete(&types.Knowledge{}).Error)

	owned, charged, err := repo.DeleteKnowledgeListReportingAndChargeStorage(
		ctx, 10, []string{"kn-claimed", "kn-completed", "kn-taken"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"kn-claimed", "kn-completed"}, owned,
		"the ownership arbitration must still report exactly the rows this call removed")
	require.Equal(t, int64(-150), charged, "only the owned rows are charged")

	settled := softDeletedRow(t, db, "kn-claimed")
	require.Equal(t, types.ParseStatusFailed, settled.ParseStatus)
	require.Equal(t, "deleted by user", settled.ErrorMessage)

	kept := softDeletedRow(t, db, "kn-completed")
	require.Equal(t, types.ParseStatusCompleted, kept.ParseStatus)
	require.Empty(t, kept.ErrorMessage)

	// The row another delete removed is left exactly as it was: the settlement is
	// scoped to live rows, so it cannot claim a removal it did not perform.
	notOurs := softDeletedRow(t, db, "kn-taken")
	require.Equal(t, types.ParseStatusCompleted, notOurs.ParseStatus)
}

// PostgreSQL is the driver that matters in production: it evaluates the CASE the
// same way, but a statement that only works on SQLite would pass every case
// above, so both deletes are exercised again here.
func TestDeleteKnowledgeSettlePostgres(t *testing.T) {
	db := postgresReplaceSchema(t)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.Tenant{}))
	ctx := context.Background()
	repo := NewKnowledgeRepository(db)

	const tenantID = uint64(12)
	require.NoError(t, db.Create(&types.Tenant{ID: tenantID, Name: "t", StorageUsed: 1000}).Error)

	t.Run("plain delete", func(t *testing.T) {
		claimed := &types.Knowledge{
			ID: "pg-claimed", TenantID: tenantID, KnowledgeBaseID: "kb", Type: "file",
			ParseStatus: types.ParseStatusDeleting, ErrorMessage: "delete started",
		}
		completed := &types.Knowledge{
			ID: "pg-completed", TenantID: tenantID, KnowledgeBaseID: "kb", Type: "file",
			ParseStatus: types.ParseStatusCompleted,
		}
		require.NoError(t, repo.CreateKnowledge(ctx, claimed))
		require.NoError(t, repo.CreateKnowledge(ctx, completed))

		owned, err := repo.DeleteKnowledgeListReporting(ctx, tenantID, []string{"pg-claimed", "pg-completed"})
		require.NoError(t, err)
		require.ElementsMatch(t, []string{"pg-claimed", "pg-completed"}, owned)

		settled := softDeletedRow(t, db, "pg-claimed")
		require.Equal(t, types.ParseStatusFailed, settled.ParseStatus)
		require.Equal(t, "deleted by user", settled.ErrorMessage)

		kept := softDeletedRow(t, db, "pg-completed")
		require.Equal(t, types.ParseStatusCompleted, kept.ParseStatus)
		require.Empty(t, kept.ErrorMessage)
	})

	t.Run("delete charging storage", func(t *testing.T) {
		claimed := &types.Knowledge{
			ID: "pg-charged-claimed", TenantID: tenantID, KnowledgeBaseID: "kb", Type: "file",
			ParseStatus: types.ParseStatusDeleting, ErrorMessage: "delete started", StorageSize: 40,
		}
		completed := &types.Knowledge{
			ID: "pg-charged-completed", TenantID: tenantID, KnowledgeBaseID: "kb", Type: "file",
			ParseStatus: types.ParseStatusCompleted, StorageSize: 60,
		}
		require.NoError(t, repo.CreateKnowledge(ctx, claimed))
		require.NoError(t, repo.CreateKnowledge(ctx, completed))

		owned, charged, err := repo.DeleteKnowledgeListReportingAndChargeStorage(
			ctx, tenantID, []string{"pg-charged-claimed", "pg-charged-completed"})
		require.NoError(t, err)
		require.ElementsMatch(t, []string{"pg-charged-claimed", "pg-charged-completed"}, owned)
		require.Equal(t, int64(-100), charged)

		settled := softDeletedRow(t, db, "pg-charged-claimed")
		require.Equal(t, types.ParseStatusFailed, settled.ParseStatus)
		require.Equal(t, "deleted by user", settled.ErrorMessage)

		kept := softDeletedRow(t, db, "pg-charged-completed")
		require.Equal(t, types.ParseStatusCompleted, kept.ParseStatus)
		require.Empty(t, kept.ErrorMessage)
	})
}
