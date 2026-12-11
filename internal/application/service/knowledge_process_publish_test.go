package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type coreFlowChunkStore struct {
	parentChildChunkService
	active     map[string]*types.Chunk
	failDelete bool
}

// Exercise the actual SQL repository: a failed publication must roll back both
// document state and accounting before the queue can advance to post-process.
func TestProcessChunksPublishesStateAndStorageAtomically(t *testing.T) {
	for _, fault := range []string{"none", "knowledge", "usage"} {
		t.Run(fault, func(t *testing.T) {
			ctx, svc, kb, k, chunks, _, _ := chunkIndexWindowFixture(t.Context(), 1)
			k.EnableStatus = "disabled"
			db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "publish.db")), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
			require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.Tenant{}))
			require.NoError(t, db.Create(&types.Tenant{ID: 1, StorageUsed: 100}).Error)
			require.NoError(t, db.Create(k).Error)
			svc.repo = repository.NewKnowledgeRepository(db)
			svc.tenantRepo = repository.NewTenantRepository(db)
			queue := &coreFlowTaskQueue{}
			svc.task = queue
			if fault == "knowledge" {
				require.NoError(t, db.Exec(`CREATE TRIGGER fail_publish BEFORE UPDATE OF enable_status ON knowledges
					BEGIN SELECT RAISE(FAIL, 'forced knowledge save failure'); END`).Error)
			}
			if fault == "usage" {
				require.NoError(t, db.Exec(`CREATE TRIGGER fail_publish BEFORE UPDATE OF storage_used ON tenants
					BEGIN SELECT RAISE(FAIL, 'forced usage save failure'); END`).Error)
			}
			// Start with an independent snapshot, as a queue worker does.
			worker, err := svc.repo.GetKnowledgeByID(ctx, k.TenantID, k.ID)
			require.NoError(t, err)
			err = svc.processChunks(ctx, kb, worker, chunks)
			stored, readErr := svc.repo.GetKnowledgeByID(ctx, k.TenantID, k.ID)
			require.NoError(t, readErr)
			tenant, readErr := svc.tenantRepo.GetTenantByID(ctx, 1)
			require.NoError(t, readErr)
			if fault != "none" {
				require.ErrorContains(t, err, "forced "+fault+" save failure")
				require.Equal(t, "disabled", stored.EnableStatus)
				require.Zero(t, stored.StorageSize)
				require.EqualValues(t, 100, tenant.StorageUsed)
				require.Empty(t, queue.tasks)
				require.Equal(t, "disabled", worker.EnableStatus,
					"failed publication must not mutate the worker's committed snapshot")
				require.NoError(t, db.Exec("DROP TRIGGER fail_publish").Error)
			} else {
				require.NoError(t, err)
				require.Equal(t, "enabled", stored.EnableStatus)
				require.Positive(t, stored.StorageSize)
				require.Equal(t, 100+stored.StorageSize, tenant.StorageUsed)
			}

			// Retrying a failed publish must charge once. Retrying an already
			// successful publish must not charge the same index a second time.
			for range 2 {
				worker, err = svc.repo.GetKnowledgeByID(ctx, k.TenantID, k.ID)
				require.NoError(t, err)
				retryTenant, err := svc.tenantRepo.GetTenantByID(ctx, 1)
				require.NoError(t, err)
				retryTenant.RetrieverEngines = ctx.Value(types.TenantInfoContextKey).(*types.Tenant).RetrieverEngines
				retryCtx := context.WithValue(ctx, types.TenantInfoContextKey, retryTenant)
				require.NoError(t, svc.processChunks(retryCtx, kb, worker, chunks))
				stored, err = svc.repo.GetKnowledgeByID(ctx, k.TenantID, k.ID)
				require.NoError(t, err)
				tenant, err = svc.tenantRepo.GetTenantByID(ctx, 1)
				require.NoError(t, err)
				require.Equal(t, "enabled", stored.EnableStatus)
				require.Positive(t, stored.StorageSize)
				require.Equal(t, 100+stored.StorageSize, tenant.StorageUsed)
			}
		})
	}
}

func (r *coreFlowChunkStore) DeleteChunksByKnowledgeID(context.Context, uint64, string) error {
	if r.failDelete {
		return errors.New("probe: chunk delete unavailable")
	}
	r.active = make(map[string]*types.Chunk)
	return nil
}

func (r *coreFlowChunkStore) CreateChunks(_ context.Context, chunks []*types.Chunk) error {
	for _, chunk := range chunks {
		stored := *chunk
		r.active[stored.ID] = &stored
	}
	return nil
}

type coreFlowIndexStore struct {
	chunkIndexWindowEngine
	failDelete bool
}

func (r *coreFlowIndexStore) DeleteByKnowledgeIDList(context.Context, []string, int, string) error {
	if r.failDelete {
		return errors.New("probe: index delete unavailable")
	}
	r.indexed = nil
	return nil
}

type coreFlowTaskQueue struct{ tasks []string }

func (q *coreFlowTaskQueue) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	q.tasks = append(q.tasks, task.Type())
	return nil, nil
}

func TestProcessChunksStopsAfterReplacementCleanupFailure(t *testing.T) {
	for _, fault := range []string{"none", "chunks", "index"} {
		t.Run(fault, func(t *testing.T) {
			ctx, svc, kb, k, chunks, _, _ := chunkIndexWindowFixture(context.Background(), 1)
			k.EnableStatus = "enabled"
			rows := &coreFlowChunkStore{active: map[string]*types.Chunk{
				"old-chunk": {ID: "old-chunk", KnowledgeID: k.ID, Content: "old answer"},
			}, failDelete: fault == "chunks"}
			index := &coreFlowIndexStore{failDelete: fault == "index"}
			index.indexed = []types.IndexInfo{{ChunkID: "old-chunk", KnowledgeID: k.ID, Content: "old answer"}}
			svc.chunkRepo = rows
			svc.retrieveEngine = parentChildRetrieveRegistry{engine: index}
			err := svc.processChunks(ctx, kb, k, chunks)
			_, oldChunk := rows.active["old-chunk"]
			oldIndex := false
			for _, item := range index.indexed {
				oldIndex = oldIndex || item.ChunkID == "old-chunk"
			}
			t.Logf("[CORE-FLOW] fault=%s err=%v active_chunks=%d index_rows=%d old_chunk=%v old_index=%v enabled=%s",
				fault, err, len(rows.active), len(index.indexed), oldChunk, oldIndex, k.EnableStatus)
			if fault == "none" {
				require.NoError(t, err)
				assert.False(t, oldChunk)
				assert.False(t, oldIndex)
				assert.Len(t, rows.active, 1)
				assert.Len(t, index.indexed, 1)
				return
			}
			assert.Error(t, err, "cleanup failure must reach the task retry loop")
			assert.Empty(t, index.indexSizes, "do not index replacement after failed cleanup")
			rows.failDelete, index.failDelete = false, false
			require.NoError(t, svc.processChunks(ctx, kb, k, chunks))
			require.Len(t, rows.active, 1)
			require.NotContains(t, rows.active, "old-chunk")
			require.Len(t, index.indexed, 1)
			require.NotEqual(t, "old-chunk", index.indexed[0].ChunkID)
		})
	}
}
