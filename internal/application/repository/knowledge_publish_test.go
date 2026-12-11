package repository

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func publishFixture(t *testing.T, backend string) (*gorm.DB, interfaces.KnowledgeRepository, *types.Knowledge) {
	t.Helper()
	var db *gorm.DB
	if backend == "postgres" {
		db, _ = finalizeAttemptPostgresDB(t)
	} else {
		var err error
		db, err = gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "publish.db")), &gorm.Config{})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	}
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.Tenant{}, &types.KnowledgeProcessingSpan{}))
	require.NoError(t, db.Create(&types.Tenant{ID: 1, Name: "workspace", StorageUsed: 100}).Error)
	k := &types.Knowledge{
		ID: uuid.NewString(), TenantID: 1, KnowledgeBaseID: uuid.NewString(),
		FilePath: "source.md", ParseStatus: types.ParseStatusProcessing, EnableStatus: "disabled",
		StorageSize: 20, Metadata: types.JSON(`{"keep":"metadata"}`), PendingSubtasksCount: 3,
	}
	require.NoError(t, db.Create(k).Error)
	k.StorageSize = 40
	k.EnableStatus = "enabled"
	now := time.Now()
	k.ProcessedAt = &now
	return db, NewKnowledgeRepository(db), k
}

func TestPublishKnowledgeIndexChargesPersistedDeltaOnce(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			db, repo, k := publishFixture(t, backend)
			for i, size := range []int64{40, 40, 10, 0} {
				k.StorageSize = size
				// Publication must not overwrite independently edited metadata
				// or the atomic orchestration counter from a worker snapshot.
				k.Metadata = nil
				k.PendingSubtasksCount = 0
				applied, delta, err := repo.PublishKnowledgeIndex(t.Context(), k, 0)
				require.NoError(t, err)
				require.True(t, applied)
				require.Equal(t, []int64{20, 0, -30, -10}[i], delta)
				stored, err := repo.GetKnowledgeByID(t.Context(), 1, k.ID)
				require.NoError(t, err)
				require.Equal(t, size, stored.StorageSize)
				require.Equal(t, "enabled", stored.EnableStatus)
				require.JSONEq(t, `{"keep":"metadata"}`, string(stored.Metadata))
				require.Equal(t, 3, stored.PendingSubtasksCount)
				tenant, err := NewTenantRepository(db).GetTenantByID(t.Context(), 1)
				require.NoError(t, err)
				require.Equal(t, 80+size, tenant.StorageUsed)
			}
		})
	}
}

func TestPublishKnowledgeIndexRejectsChangedKnowledge(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		for _, change := range []string{
			"cancelled", "deleting", "completed", "finalizing", "source",
			"kb", "tenant", "deleted", "missing", "attempt",
		} {
			t.Run(backend+"/"+change, func(t *testing.T) {
				db, repo, k := publishFixture(t, backend)
				switch change {
				case "source":
					require.NoError(t, repo.UpdateKnowledgeColumn(t.Context(), k.ID, "file_path", "replacement.md"))
				case "kb":
					k.KnowledgeBaseID = uuid.NewString()
				case "tenant":
					k.TenantID = 2
				case "deleted":
					require.NoError(t, db.Delete(&types.Knowledge{}, "id = ?", k.ID).Error)
				case "missing":
					require.NoError(t, db.Unscoped().Delete(&types.Knowledge{}, "id = ?", k.ID).Error)
				case "attempt":
					seedFinalizerSpan(t, db, k.ID, 2)
				default:
					require.NoError(t, repo.UpdateKnowledgeColumn(t.Context(), k.ID, "parse_status", change))
				}
				applied, delta, err := repo.PublishKnowledgeIndex(t.Context(), k, 1)
				require.NoError(t, err)
				require.False(t, applied)
				require.Zero(t, delta)
				tenant, err := NewTenantRepository(db).GetTenantByID(t.Context(), 1)
				require.NoError(t, err)
				require.EqualValues(t, 100, tenant.StorageUsed)
				var count int64
				err = db.Model(&types.Knowledge{}).Where("enable_status = ?", "enabled").Count(&count).Error
				require.NoError(t, err)
				require.Zero(t, count, "publication must not resurrect or enable a changed row")
			})
		}
	}
}

func TestPublishKnowledgeIndexMissingTenantRollsBack(t *testing.T) {
	db, repo, k := publishFixture(t, "sqlite")
	require.NoError(t, db.Delete(&types.Tenant{}, "id = ?", 1).Error)
	applied, delta, err := repo.PublishKnowledgeIndex(t.Context(), k, 0)
	require.ErrorContains(t, err, "tenant not found")
	require.False(t, applied)
	require.Zero(t, delta)
	stored, err := repo.GetKnowledgeByID(t.Context(), 1, k.ID)
	require.NoError(t, err)
	require.Equal(t, "disabled", stored.EnableStatus)
	require.EqualValues(t, 20, stored.StorageSize)
}

func TestPublishKnowledgeIndexAcceptsLegacyNullFilePath(t *testing.T) {
	db, repo, k := publishFixture(t, "sqlite")
	require.NoError(t, db.Model(&types.Knowledge{}).Where("id = ?", k.ID).UpdateColumn("file_path", nil).Error)
	k.FilePath = ""
	applied, delta, err := repo.PublishKnowledgeIndex(t.Context(), k, 0)
	require.NoError(t, err)
	require.True(t, applied)
	require.EqualValues(t, 20, delta)
}

func TestPublishKnowledgeIndexSerializesDuplicatePostgresDeliveries(t *testing.T) {
	db, repo, k := publishFixture(t, "postgres")
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	deltas := make(chan int64, 8)
	for range 8 {
		wg.Go(func() {
			candidate := *k
			_, delta, err := repo.PublishKnowledgeIndex(context.Background(), &candidate, 0)
			errs <- err
			deltas <- delta
		})
	}
	wg.Wait()
	close(errs)
	close(deltas)
	for err := range errs {
		require.NoError(t, err)
	}
	var charged int64
	for delta := range deltas {
		charged += delta
	}
	require.EqualValues(t, 20, charged)
	tenant, err := NewTenantRepository(db).GetTenantByID(t.Context(), 1)
	require.NoError(t, err)
	require.EqualValues(t, 120, tenant.StorageUsed)
}
