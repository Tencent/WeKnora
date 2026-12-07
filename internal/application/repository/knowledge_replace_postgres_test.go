package repository

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestReplaceKnowledgePostgresRollbackAndCommit(t *testing.T) {
	dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_REPOSITORY_TEST_POSTGRES_DSN for PostgreSQL replacement tests")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	adminSQL, err := admin.DB()
	require.NoError(t, err)
	schema := "knowledge_replace_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() {
		require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
		require.NoError(t, adminSQL.Close())
	})
	separator := " "
	if strings.Contains(dsn, "://") {
		separator = "?"
		if strings.Contains(dsn, "?") {
			separator = "&"
		}
	}
	db, err := gorm.Open(postgres.Open(dsn+separator+"search_path="+schema), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.KnowledgeTagRelation{}))
	ctx := context.Background()
	repo := NewKnowledgeRepository(db)
	old := &types.Knowledge{ID: "old", TenantID: 7, KnowledgeBaseID: "kb", Type: "file"}
	occupied := &types.Knowledge{ID: "occupied", TenantID: 7, KnowledgeBaseID: "kb", Type: "file"}
	require.NoError(t, repo.CreateKnowledge(ctx, old))
	require.NoError(t, repo.CreateKnowledge(ctx, occupied))
	old, err = repo.GetKnowledgeByID(ctx, 7, old.ID)
	require.NoError(t, err)
	require.NoError(t, repo.SetKnowledgeTags(ctx, old.ID, []string{"old-tag"}))
	replacement := &types.Knowledge{ID: occupied.ID, TenantID: 7, KnowledgeBaseID: "kb", Type: "file"}
	require.Error(t, repo.ReplaceKnowledge(ctx, old, replacement, []string{"new-tag"}))
	retained, err := repo.GetKnowledgeByID(ctx, 7, old.ID)
	require.NoError(t, err, "failed insertion must roll back the retirement")
	require.False(t, retained.DeletedAt.Valid)
	var tags []types.KnowledgeTagRelation
	require.NoError(t, db.Where("knowledge_id = ?", old.ID).Find(&tags).Error)
	require.Len(t, tags, 1)
	require.Equal(t, "old-tag", tags[0].TagID)
	replacement.ID = "new"
	require.NoError(t, repo.ReplaceKnowledge(ctx, old, replacement, []string{"new-tag"}))
	_, err = repo.GetKnowledgeByID(ctx, 7, old.ID)
	require.Error(t, err)
	_, err = repo.GetKnowledgeByID(ctx, 7, replacement.ID)
	require.NoError(t, err)
	tags = nil
	require.NoError(t, db.Where("knowledge_id = ?", replacement.ID).Find(&tags).Error)
	require.Len(t, tags, 1)
	require.Equal(t, "new-tag", tags[0].TagID)
	replacement.ID = "stale-replacement"
	require.ErrorContains(t, repo.ReplaceKnowledge(ctx, old, replacement, nil), "knowledge changed")
}

// postgresReplaceSchema opens a throwaway schema on the PostgreSQL instance so
// these tests never touch the application's tables. It skips when no DSN is set.
func postgresReplaceSchema(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_REPOSITORY_TEST_POSTGRES_DSN for PostgreSQL replacement tests")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	adminSQL, err := admin.DB()
	require.NoError(t, err)
	schema := "knowledge_charge_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() {
		require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
		require.NoError(t, adminSQL.Close())
	})
	separator := " "
	if strings.Contains(dsn, "://") {
		separator = "?"
		if strings.Contains(dsn, "?") {
			separator = "&"
		}
	}
	db, err := gorm.Open(postgres.Open(dsn+separator+"search_path="+schema), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	return db
}

// TestReplaceKnowledgePostgresChargesRetiredStorage covers what sqlite cannot:
// the row lock and the rollback of the tenant deduction on a real PostgreSQL.
//
// The sqlite cases prove the arithmetic; only PostgreSQL proves that a failed
// replacement leaves the counter alone and that concurrent replacements of the
// same tenant do not lose each other's deduction.
func TestReplaceKnowledgePostgresChargesRetiredStorage(t *testing.T) {
	db := postgresReplaceSchema(t)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.KnowledgeTagRelation{}, &types.Tenant{}))
	ctx := context.Background()
	repo := NewKnowledgeRepository(db)

	const tenantID = uint64(7)
	require.NoError(t, db.Create(&types.Tenant{ID: tenantID, Name: "t", StorageUsed: 1000}).Error)
	storageUsed := func() int64 {
		var tenant types.Tenant
		require.NoError(t, db.First(&tenant, tenantID).Error)
		return tenant.StorageUsed
	}

	// A successful replacement charges the retired row's size.
	retired := &types.Knowledge{
		ID: "retired", TenantID: tenantID, KnowledgeBaseID: "kb", Type: "file", StorageSize: 400,
	}
	require.NoError(t, repo.CreateKnowledge(ctx, retired))
	retired, err := repo.GetKnowledgeByID(ctx, tenantID, retired.ID)
	require.NoError(t, err)
	require.NoError(t, repo.ReplaceKnowledge(
		ctx, retired, &types.Knowledge{ID: "fresh", TenantID: tenantID, KnowledgeBaseID: "kb", Type: "file"}, nil))
	require.EqualValues(t, 600, storageUsed())

	// A failed insert rolls the retirement AND the deduction back together.
	failing := &types.Knowledge{
		ID: "failing", TenantID: tenantID, KnowledgeBaseID: "kb", Type: "file", StorageSize: 250,
	}
	require.NoError(t, repo.CreateKnowledge(ctx, failing))
	failing, err = repo.GetKnowledgeByID(ctx, tenantID, failing.ID)
	require.NoError(t, err)
	require.NoError(t, repo.CreateKnowledge(ctx, &types.Knowledge{
		ID: "occupied", TenantID: tenantID, KnowledgeBaseID: "kb", Type: "file",
	}))
	replacement := &types.Knowledge{ID: "occupied", TenantID: tenantID, KnowledgeBaseID: "kb", Type: "file"}
	require.Error(t, repo.ReplaceKnowledge(ctx, failing, replacement, nil))
	require.EqualValues(t, 600, storageUsed(), "a rolled-back replacement must not charge the tenant")
	retained, err := repo.GetKnowledgeByID(ctx, tenantID, failing.ID)
	require.NoError(t, err, "the retired row must still be live after a rollback")
	require.False(t, retained.DeletedAt.Valid)

	// A stale snapshot retires nothing, so it charges nothing.
	stale := &types.Knowledge{
		ID: "stale", TenantID: tenantID, KnowledgeBaseID: "kb", Type: "file", StorageSize: 120,
	}
	require.NoError(t, repo.CreateKnowledge(ctx, stale))
	stale, err = repo.GetKnowledgeByID(ctx, tenantID, stale.ID)
	require.NoError(t, err)
	require.NoError(t, db.Model(&types.Knowledge{}).Where("id = ?", stale.ID).
		Update("title", "changed elsewhere").Error)
	require.ErrorContains(t, repo.ReplaceKnowledge(ctx, stale, &types.Knowledge{
		ID: "stale-new", TenantID: tenantID, KnowledgeBaseID: "kb", Type: "file",
	}, nil), "knowledge changed")
	require.EqualValues(t, 600, storageUsed(), "a stale snapshot must not charge the tenant")
}

// TestReplaceKnowledgePostgresConcurrentDeductionsDoNotLoseUpdates exercises the
// SELECT ... FOR UPDATE in chargeTenantStorageInTx.
//
// The counter is a read-modify-write: without the lock, concurrent replacements
// of one tenant read the same value and write it back, so all but one deduction
// disappears. sqlite ignores the locking clause, which is why this case only
// exists for PostgreSQL.
func TestReplaceKnowledgePostgresConcurrentDeductionsDoNotLoseUpdates(t *testing.T) {
	db := postgresReplaceSchema(t)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.KnowledgeTagRelation{}, &types.Tenant{}))
	ctx := context.Background()
	repo := NewKnowledgeRepository(db)

	const (
		tenantID  = uint64(9)
		perRow    = 100
		replacees = 5
	)
	require.NoError(t, db.Create(&types.Tenant{ID: tenantID, Name: "t", StorageUsed: 1000}).Error)

	pairs := make([][2]*types.Knowledge, 0, replacees)
	for i := 0; i < replacees; i++ {
		old := &types.Knowledge{
			ID: fmt.Sprintf("old-%d", i), TenantID: tenantID, KnowledgeBaseID: "kb",
			Type: "file", StorageSize: perRow,
		}
		require.NoError(t, repo.CreateKnowledge(ctx, old))
		old, err := repo.GetKnowledgeByID(ctx, tenantID, old.ID)
		require.NoError(t, err)
		pairs = append(pairs, [2]*types.Knowledge{
			old,
			{ID: fmt.Sprintf("new-%d", i), TenantID: tenantID, KnowledgeBaseID: "kb", Type: "file"},
		})
	}

	var wg sync.WaitGroup
	errs := make(chan error, len(pairs))
	for _, pair := range pairs {
		wg.Add(1)
		go func(old, next *types.Knowledge) {
			defer wg.Done()
			if err := repo.ReplaceKnowledge(ctx, old, next, nil); err != nil {
				errs <- err
			}
		}(pair[0], pair[1])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	var tenant types.Tenant
	require.NoError(t, db.First(&tenant, tenantID).Error)
	require.EqualValues(t, 1000-perRow*replacees, tenant.StorageUsed,
		"every concurrent deduction must survive; a lost update means the counter row was not locked")
}
