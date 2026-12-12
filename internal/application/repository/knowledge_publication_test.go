package repository

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func publicationDB(t *testing.T, backend string) *gorm.DB {
	t.Helper()
	var db *gorm.DB
	if backend == "postgres" {
		db, _ = finalizeAttemptPostgresDB(t)
	} else {
		db = setupKnowledgeTestDB(t)
		require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.KnowledgeProcessingSpan{}))
	}
	require.NoError(
		t,
		db.Exec(
			"CREATE UNIQUE INDEX IF NOT EXISTS span_key ON knowledge_processing_spans (knowledge_id,attempt,span_id)",
		).Error,
	)
	return db
}

func TestCreateRootConcurrent(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			db := publicationDB(t, backend)
			id := seedFinalizerKnowledge(t, db)
			spans := NewKnowledgeSpanRepository(db)
			const count = 8
			var wg sync.WaitGroup
			start := make(chan struct{})
			rows := make([]types.KnowledgeProcessingSpan, count)
			errs := make([]error, count)
			for i := range rows {
				wg.Go(func() {
					<-start
					rows[i] = types.KnowledgeProcessingSpan{
						KnowledgeID: id, SpanID: uuid.NewString(), Name: "knowledge_processing",
						Kind: types.SpanKindRoot, Status: types.SpanStatusRunning,
					}
					errs[i] = spans.CreateRoot(context.Background(), &rows[i], nil)
				})
			}
			close(start)
			wg.Wait()
			attempts := map[int]bool{}
			for i, row := range rows {
				require.NoError(t, errs[i])
				require.Positive(t, row.Attempt)
				attempts[row.Attempt] = true
			}
			require.Len(t, attempts, count)
			latest, err := spans.LatestAttempt(context.Background(), id)
			require.NoError(t, err)
			require.Equal(t, count, latest)
		})
	}
}

func TestParsePublicationFencesWritersAndCompletion(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			db := publicationDB(t, backend)
			require.NoError(t, db.AutoMigrate(&types.Tenant{}, &types.Chunk{}, &types.TaskPendingOp{}))
			require.NoError(t, db.Create(&types.Tenant{ID: 1, Name: "中文团队", StorageQuota: 100}).Error)
			id := seedFinalizerKnowledge(t, db)
			ctx := context.Background()
			repo := NewKnowledgeRepository(db)
			store := repo.(KnowledgeIndexStore)
			doc, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			seedFinalizerSpan(t, db, id, 2)
			chunk := &types.Chunk{
				ID: uuid.NewString(), TenantID: 1, KnowledgeID: id, KnowledgeBaseID: doc.KnowledgeBaseID,
				Content: "已发布的手册", ChunkType: types.ChunkTypeText, IsEnabled: true,
			}
			publish := func(attempt int) (IndexPublication, error) {
				op := &types.TaskPendingOp{Payload: []byte(`{"language":"zh-CN"}`)}
				return store.PublishKnowledgeIndex(ctx, doc, attempt, []*types.Chunk{chunk}, op, nil, "")
			}
			for _, stale := range []int{1, 3} {
				result, err := publish(stale)
				require.NoError(t, err)
				require.False(t, result.Applied)
			}
			doc.StorageSize = 101
			_, err = publish(2)
			require.ErrorContains(t, err, "quota")
			doc.StorageSize = 86
			result, err := publish(2)
			require.NoError(t, err)
			require.True(t, result.Applied)
			require.EqualValues(t, 86, result.StorageDelta)
			result, err = publish(2)
			require.NoError(t, err)
			require.False(t, result.Applied)
			doc.ParseStatus = types.ParseStatusFailed
			saved, err := store.SaveParseProgress(ctx, doc, 2, false)
			require.NoError(t, err)
			require.False(t, saved)
			var tenant types.Tenant
			require.NoError(t, db.First(&tenant, 1).Error)
			require.EqualValues(t, 86, tenant.StorageUsed)
			requirePending := func(n int64) {
				var count int64
				require.NoError(t, db.Model(&types.TaskPendingOp{}).Where("scope_id = ?", id).Count(&count).Error)
				require.Equal(t, n, count)
			}
			ok, err := repo.SetFinalizing(ctx, id, 2, 1)
			require.NoError(t, err)
			require.False(t, ok)
			ok, err = repo.CompleteProcessingWithoutSubtasks(ctx, id, 1)
			require.NoError(t, err)
			require.False(t, ok)
			requirePending(1)
			ok, err = repo.SetFinalizing(ctx, id, 2, 2)
			require.NoError(t, err)
			require.True(t, ok)
			requirePending(0)
			ok, err = repo.SetFinalizing(ctx, id, 9, 2)
			require.NoError(t, err)
			require.False(t, ok)
			current, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			require.Equal(t, 2, current.PendingSubtasksCount)
		})
	}
}

func TestParsePublicationGuardsTableSummariesAndLateErrors(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			db := publicationDB(t, backend)
			require.NoError(t, db.AutoMigrate(&types.TaskPendingOp{}, &types.Chunk{}))
			ctx := context.Background()
			repo := NewKnowledgeRepository(db)
			store := repo.(KnowledgeIndexStore)
			id := seedFinalizerKnowledge(t, db)
			seedFinalizerSpan(t, db, id, 2)
			doc, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			// Transport timed out after a worker transitioned to processing.
			doc.ParseStatus = types.ParseStatusFailed
			doc.ErrorMessage = "queue timeout"
			require.NoError(t, store.FailPendingParse(ctx, doc, 2))
			saved, err := store.SaveParseProgress(ctx, doc, 1, false)
			require.NoError(t, err)
			require.False(t, saved)
			current, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			require.Equal(t, types.ParseStatusProcessing, current.ParseStatus)
			publish := func(attempt int, body string) bool {
				chunk := &types.Chunk{
					ID: uuid.NewString(), TenantID: 1, KnowledgeID: id, KnowledgeBaseID: doc.KnowledgeBaseID,
					Content: body, ChunkType: types.ChunkTypeTableSummary, IsEnabled: true,
				}
				ok, err := store.PublishTableChunks(ctx, current, attempt, []*types.Chunk{chunk})
				require.NoError(t, err)
				return ok
			}
			require.False(t, publish(1, "旧版"))
			require.True(t, publish(2, "新版"))
			require.False(t, publish(2, "重复"))
			var bodies []string
			require.NoError(t, db.Model(&types.Chunk{}).Where("knowledge_id = ?", id).Pluck("content", &bodies).Error)
			require.Equal(t, []string{"新版"}, bodies)
		})
	}
}

func TestParsePublicationTransferRollsBackLosingRoot(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			ctx := context.Background()
			db := publicationDB(t, backend)
			id := seedFinalizerKnowledge(t, db)
			seedFinalizerSpan(t, db, id, 1)
			repo := NewKnowledgeRepository(db)
			before, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			dst := uuid.NewString()
			move := func(source types.Knowledge) error {
				after := source
				after.KnowledgeBaseID = dst
				after.ParseStatus = types.ParseStatusPending
				root := &types.KnowledgeProcessingSpan{
					KnowledgeID: id, SpanID: uuid.NewString(), Name: "knowledge_processing",
					Kind: types.SpanKindRoot, Status: types.SpanStatusRunning,
				}
				return repo.(KnowledgeIndexStore).CheckpointMovedParse(ctx, &source, &after, root, func(n int) error {
					require.Equal(t, 2, n)
					after.Metadata = types.JSON(`{"_knowledge_transfer":{"parse_attempt":2}}`)
					return nil
				})
			}
			stale := *before
			stale.UpdatedAt = stale.UpdatedAt.Add(-time.Second)
			require.ErrorContains(t, move(stale), "changed during transfer")
			spans := NewKnowledgeSpanRepository(db)
			latest, err := spans.LatestAttempt(ctx, id)
			require.NoError(t, err)
			require.Equal(t, 1, latest)
			require.NoError(t, move(*before))
			require.Error(t, move(*before))
			latest, err = spans.LatestAttempt(ctx, id)
			require.NoError(t, err)
			require.Equal(t, 2, latest)
			moved, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			require.Equal(t, dst, moved.KnowledgeBaseID)
			require.JSONEq(t, `{"_knowledge_transfer":{"parse_attempt":2}}`, string(moved.Metadata))
		})
	}
}

func TestParsePublicationFencesReplacedFilesAndImages(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			ctx := context.Background()
			db := publicationDB(t, backend)
			require.NoError(t, db.AutoMigrate(&types.TaskPendingOp{}, &types.Chunk{}))
			id := seedFinalizerKnowledge(t, db)
			seedFinalizerSpan(t, db, id, 1)
			repo := NewKnowledgeRepository(db)
			store := repo.(KnowledgeIndexStore)
			doc, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			pending := &types.TaskPendingOp{Payload: []byte(`{}`)}
			image := &types.TaskPendingOp{Payload: []byte(`{}`)}
			result, err := store.PublishKnowledgeIndex(ctx, doc, 1, nil, pending, []*types.TaskPendingOp{image}, "")
			require.NoError(t, err)
			require.True(t, result.Applied)
			p := types.ImageMultimodalPayload{
				KnowledgeID: id, TenantID: 1, KnowledgeBaseID: doc.KnowledgeBaseID,
				Attempt: 1, PendingOpID: image.ID,
			}
			started, err := store.StartImage(ctx, &p)
			require.NoError(t, err)
			require.True(t, started)
			seedFinalizerSpan(t, db, id, 2)
			late := &types.Chunk{
				ID: uuid.NewString(), TenantID: 1, KnowledgeBaseID: doc.KnowledgeBaseID,
				KnowledgeID: id, ChunkType: types.ChunkTypeImageOCR, Content: "旧版扫描件",
			}
			op, applied, err := store.FinishImage(ctx, p, []*types.Chunk{late})
			require.NoError(t, err)
			require.Nil(t, op)
			require.False(t, applied)
			var count int64
			require.NoError(t, db.Model(&types.Chunk{}).Where("id = ?", late.ID).Count(&count).Error)
			require.Zero(t, count)

			doc, err = repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			require.NoError(t, store.SwapFileSource(ctx, doc, doc.FilePath, map[string]any{
				"file_path": "current.pdf", "parse_status": types.ParseStatusPending,
			}))
			require.Error(t, store.SwapFileSource(ctx, doc, "superseded.pdf", map[string]any{
				"file_path": "retired.pdf",
			}))
			current, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			require.Equal(t, "current.pdf", current.FilePath)
		})
	}
}
