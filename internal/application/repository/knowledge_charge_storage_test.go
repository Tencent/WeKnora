package repository

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// chargeFixture builds a database with a tenant and the given knowledge rows.
func chargeFixture(t *testing.T, tenantID uint64, storageUsed int64,
	rows ...*types.Knowledge,
) (*gorm.DB, interfaces.KnowledgeRepository) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "charge.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.Tenant{}))

	tenant := &types.Tenant{Name: "tenant"}
	tenant.ID = tenantID
	tenant.StorageUsed = storageUsed
	require.NoError(t, db.Create(tenant).Error)
	for _, row := range rows {
		require.NoError(t, db.Create(row).Error)
	}
	return db, NewKnowledgeRepository(db)
}

// liveKnowledge reports whether a row still exists in the default (non-deleted)
// scope, i.e. whether the soft delete was rolled back.
func liveKnowledge(t *testing.T, db *gorm.DB, id string) bool {
	t.Helper()
	var count int64
	require.NoError(t, db.Model(&types.Knowledge{}).Where("id = ?", id).Count(&count).Error)
	return count == 1
}

func tenantStorageUsed(t *testing.T, db *gorm.DB, tenantID uint64) int64 {
	t.Helper()
	var tenant types.Tenant
	require.NoError(t, db.First(&tenant, tenantID).Error)
	return tenant.StorageUsed
}

// TestDeleteKnowledgeListReportingAndChargeStorageChargesOnlyOwnedRows pins the
// arbitration: a document a concurrent delete already removed must not be
// charged again, because the deduction is permanent.
func TestDeleteKnowledgeListReportingAndChargeStorageChargesOnlyOwnedRows(t *testing.T) {
	ctx := context.Background()
	own := &types.Knowledge{
		ID: "kn-own", TenantID: 3, KnowledgeBaseID: "kb-1", Type: "file",
		ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", StorageSize: 200,
	}
	taken := &types.Knowledge{
		ID: "kn-taken", TenantID: 3, KnowledgeBaseID: "kb-1", Type: "file",
		ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", StorageSize: 300,
	}
	db, repo := chargeFixture(t, 3, 1000, own, taken)

	// A concurrent delete got kn-taken first.
	require.NoError(t, db.Where("id = ?", "kn-taken").Delete(&types.Knowledge{}).Error)

	owned, charged, err := repo.DeleteKnowledgeListReportingAndChargeStorage(
		ctx, 3, []string{"kn-own", "kn-taken"})
	require.NoError(t, err)
	require.Equal(t, []string{"kn-own"}, owned)
	require.Equal(t, int64(-200), charged)
	require.EqualValues(t, 800, tenantStorageUsed(t, db, 3))
	require.False(t, liveKnowledge(t, db, "kn-own"))
}

// TestDeleteKnowledgeListReportingAndChargeStorageRollsBackWhenChargeFails is the
// point of the transaction: when the tenant row cannot be charged, the documents
// must stay present so the caller can retry, instead of disappearing uncharged.
func TestDeleteKnowledgeListReportingAndChargeStorageRollsBackWhenChargeFails(t *testing.T) {
	ctx := context.Background()
	row := &types.Knowledge{
		ID: "kn-1", TenantID: 4, KnowledgeBaseID: "kb-1", Type: "file",
		ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", StorageSize: 200,
	}
	db, repo := chargeFixture(t, 4, 1000, row)
	// Fail the charge itself (not the soft delete) so the only thing that can
	// save the row is the rollback. A missing tenant row would be ambiguous: the
	// soft delete could also have failed on its own.
	require.NoError(t, db.Exec(`CREATE TRIGGER fail_charge BEFORE UPDATE ON tenants
		BEGIN SELECT RAISE(FAIL, 'charge unavailable'); END`).Error)

	owned, charged, err := repo.DeleteKnowledgeListReportingAndChargeStorage(ctx, 4, []string{"kn-1"})
	require.Error(t, err)
	// The failure must come from the charge, not from an earlier statement: only
	// then does the surviving row prove the rollback.
	require.Contains(t, err.Error(), "charge unavailable")
	require.Empty(t, owned)
	require.Zero(t, charged)
	require.True(t, liveKnowledge(t, db, "kn-1"),
		"a failed charge must roll the soft delete back so the delete can be retried")
}

// TestDeleteKnowledgeListReportingAndChargeStorageClampsAtZero keeps the existing
// storage semantics: a counter that would go negative means earlier accounting
// drifted, and the clamp must not spread that drift.
func TestDeleteKnowledgeListReportingAndChargeStorageClampsAtZero(t *testing.T) {
	ctx := context.Background()
	row := &types.Knowledge{
		ID: "kn-1", TenantID: 5, KnowledgeBaseID: "kb-1", Type: "file",
		ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled", StorageSize: 300,
	}
	db, repo := chargeFixture(t, 5, 100, row)

	owned, charged, err := repo.DeleteKnowledgeListReportingAndChargeStorage(ctx, 5, []string{"kn-1"})
	require.NoError(t, err)
	require.Equal(t, []string{"kn-1"}, owned)
	require.Equal(t, int64(-300), charged)
	require.EqualValues(t, 0, tenantStorageUsed(t, db, 5))
}

// TestDeleteKnowledgeListReportingAndChargeStorageSkipsMissingRows keeps the
// idempotent path: a retry that finds nothing live must not touch the tenant.
func TestDeleteKnowledgeListReportingAndChargeStorageSkipsMissingRows(t *testing.T) {
	ctx := context.Background()
	db, repo := chargeFixture(t, 6, 500)

	owned, charged, err := repo.DeleteKnowledgeListReportingAndChargeStorage(ctx, 6, []string{"kn-gone"})
	require.NoError(t, err)
	require.Empty(t, owned)
	require.Zero(t, charged)
	require.EqualValues(t, 500, tenantStorageUsed(t, db, 6))
}
