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
			published, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			failed, err := store.FailExhaustedParse(ctx, published, 2, "broker retries exhausted")
			require.NoError(t, err)
			require.False(t, failed, "durable handoff must survive a broker failure")
			result, err = publish(2)
			require.NoError(t, err)
			require.False(t, result.Applied)
			doc.ParseStatus = types.ParseStatusFailed
			saved, err := store.SaveParseProgress(ctx, doc, 2)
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
			saved, err := store.SaveParseProgress(ctx, doc, 1)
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
			prior := p
			require.NoError(t, store.ReleaseImage(ctx, p))
			started, err = store.StartImage(ctx, &p)
			require.NoError(t, err)
			require.True(t, started)
			require.Equal(t, 1, p.PriorFailures)
			require.Greater(t, p.ClaimEpoch, prior.ClaimEpoch)
			require.NoError(t, store.ReleaseImage(ctx, prior))
			started, err = store.StartImage(ctx, &prior)
			require.NoError(t, err)
			require.False(t, started)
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
			root := &types.KnowledgeProcessingSpan{
				KnowledgeID: doc.ID, Kind: types.SpanKindRoot, SpanID: uuid.NewString(),
				Name: "knowledge_processing", Status: types.SpanStatusRunning,
			}
			// A heartbeat during upload changes the timestamp, not the source.
			require.NoError(t, db.Model(&types.Knowledge{}).Where("id = ?", doc.ID).
				UpdateColumn("updated_at", time.Now().Add(time.Hour)).Error)
			_, err = store.InstallFileSource(ctx, doc, root, map[string]any{
				"file_path": "current.pdf", "parse_status": types.ParseStatusPending,
			})
			require.NoError(t, err)
			require.Error(t, store.RestoreFileSource(ctx, doc, "superseded.pdf", root.Attempt, map[string]any{
				"file_path": "retired.pdf",
			}))
			current, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			require.Equal(t, "current.pdf", current.FilePath)
		})
	}
}

func TestParsePublicationLegacyWorkersCannotCommitToNewAttempt(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			ctx := context.Background()
			db := publicationDB(t, backend)
			require.NoError(t, db.AutoMigrate(&types.TaskPendingOp{}, &types.Chunk{}))
			id := seedFinalizerKnowledge(t, db)
			repo := NewKnowledgeRepository(db)
			store := repo.(KnowledgeIndexStore)
			doc, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			root := func() *types.KnowledgeProcessingSpan {
				return &types.KnowledgeProcessingSpan{
					KnowledgeID: id, Kind: types.SpanKindRoot, SpanID: uuid.NewString(),
					Name: "knowledge_processing", Status: types.SpanStatusRunning,
				}
			}
			seedFinalizerSpan(t, db, id, 1)
			for range 2 {
				legacy, err := store.AdoptLegacyParse(ctx, doc, root())
				require.NoError(t, err)
				require.Equal(t, 2, legacy, "retry must reuse the adopted attempt")
			}
			active := root()
			require.NoError(t, NewKnowledgeSpanRepository(db).CreateRoot(ctx, active, doc))
			require.Equal(t, 3, active.Attempt)
			legacy, err := store.AdoptLegacyParse(ctx, doc, root())
			require.NoError(t, err)
			require.Zero(t, legacy)
			wiki := &types.TaskPendingOp{
				TenantID: doc.TenantID, TaskType: types.TypeWikiIngest, Scope: types.TaskScopeKnowledgeBase,
				ScopeID: doc.KnowledgeBaseID, DedupKey: id, Op: "ingest", Payload: []byte("{}"),
			}
			require.NoError(t, db.Create(wiki).Error)
			doc.ParseStatus = types.ParseStatusPending
			applied, err := store.SaveParseProgress(ctx, doc, 2)
			require.NoError(t, err)
			require.False(t, applied)
			require.NoError(t, db.First(&types.TaskPendingOp{}, wiki.ID).Error)
			table := &types.Chunk{
				ID: uuid.NewString(), KnowledgeID: id, KnowledgeBaseID: doc.KnowledgeBaseID,
				TenantID: 1, Content: "previous table", ChunkType: types.ChunkTypeTableSummary,
			}
			for _, n := range []int{0, 2, active.Attempt} {
				ok, err := store.PublishTableChunks(ctx, doc, n, []*types.Chunk{table})
				require.NoError(t, err)
				require.Equal(t, n == active.Attempt, ok)
			}
			require.NoError(t, store.WithAttemptMutation(ctx, id, 2, func() error {
				t.Fatal("stale cleanup reached the graph")
				return nil
			}))
			summary := &types.Chunk{
				ID: uuid.NewString(), TenantID: doc.TenantID, KnowledgeBaseID: doc.KnowledgeBaseID,
				KnowledgeID: id, ChunkType: types.ChunkTypeSummary, Content: "current",
			}
			doc.Description = "current"
			applied, err = store.SaveAttemptSummary(ctx, doc, active.Attempt, summary, nil)
			require.NoError(t, err)
			require.True(t, applied)
			doc.Description, summary.Content = "refreshed", "refreshed"
			applied, err = store.SaveAttemptSummary(ctx, doc, active.Attempt, nil, []*types.Chunk{summary})
			require.NoError(t, err)
			require.True(t, applied)
			doc.Description, summary.Content = "stale", "stale"
			for _, attempt := range []int{0, 2} {
				applied, err = store.SaveAttemptSummary(ctx, doc, attempt, nil, []*types.Chunk{summary})
				require.NoError(t, err)
				require.False(t, applied)
			}
			var current types.Chunk
			require.NoError(t, db.First(&current, "id = ?", summary.ID).Error)
			require.Equal(t, "refreshed", current.Content)
			fresh, err := repo.GetKnowledgeByID(ctx, doc.TenantID, id)
			require.NoError(t, err)
			require.Equal(t, "refreshed", fresh.Description)
			_, applied, err = store.FinishImage(ctx, types.ImageMultimodalPayload{
				TenantID: 1, KnowledgeID: id, KnowledgeBaseID: doc.KnowledgeBaseID,
			}, nil)
			require.NoError(t, err)
			require.False(t, applied)
			ok, err := repo.SetFinalizing(ctx, id, 1, 0)
			require.NoError(t, err)
			require.False(t, ok)
			ok, err = repo.SetFinalizing(ctx, id, 1, active.Attempt)
			require.NoError(t, err)
			require.True(t, ok)
			count, promoted, err := repo.FinalizeSubtask(ctx, id, 0)
			require.NoError(t, err)
			require.False(t, promoted)
			require.Equal(t, 1, count)
		})
	}
}

func TestParsePublicationReparseRespectsCancellationAndManualRevision(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			ctx := context.Background()
			db := publicationDB(t, backend)
			require.NoError(t, db.AutoMigrate(&types.TaskPendingOp{}))
			repo := NewKnowledgeRepository(db)
			store := repo.(KnowledgeIndexStore)
			id := seedFinalizerKnowledge(t, db)
			root := func() *types.KnowledgeProcessingSpan {
				return &types.KnowledgeProcessingSpan{
					KnowledgeID: id, Kind: types.SpanKindRoot, SpanID: uuid.NewString(),
					Name: "knowledge_processing", Status: types.SpanStatusRunning,
				}
			}
			doc, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			doc.Type = types.KnowledgeTypeManual
			require.NoError(t, doc.SetManualMetadata(types.NewManualKnowledgeMetadata(
				"初稿", types.ManualKnowledgeStatusPublish, 1)))
			require.NoError(t, repo.UpdateKnowledge(ctx, doc))
			require.NoError(t, repo.UpdateKnowledgeColumn(ctx, id, "parse_status", types.ParseStatusCancelled))
			require.Error(t, store.BeginReparse(ctx, doc, root(), nil))
			cancelled, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			require.Equal(t, types.ParseStatusCancelled, cancelled.ParseStatus)
			active := root()
			require.NoError(t, store.BeginReparse(ctx, cancelled, active, nil))
			require.Equal(t, 1, active.Attempt)
			manual, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			require.Equal(t, types.ParseStatusPending, manual.ParseStatus)
			old := *manual
			require.NoError(t, manual.SetManualMetadata(types.NewManualKnowledgeMetadata(
				"定稿", types.ManualKnowledgeStatusPublish, 2)))
			require.NoError(t, repo.UpdateKnowledge(ctx, manual))
			old.ParseStatus = types.ParseStatusProcessing
			applied, err := store.SaveParseProgress(ctx, &old, active.Attempt)
			require.NoError(t, err)
			require.False(t, applied, "stale worker resumed in the edit-to-enqueue window")
			on := true
			overrides := &types.KnowledgeProcessOverrides{SummaryEnabled: &on}
			require.NoError(t, old.SetProcessOverrides(overrides))
			require.ErrorContains(t, store.BeginReparse(ctx, &old, root(), overrides), "revision changed")
			fresh, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			meta, err := fresh.ManualMetadata()
			require.NoError(t, err)
			require.Equal(t, "定稿", meta.Content)
			require.NoError(t, repo.UpdateKnowledgeColumn(ctx, id, "parse_status", types.ParseStatusCancelled))
			manual.ParseStatus = types.ParseStatusProcessing
			applied, err = store.SaveParseProgress(ctx, manual, active.Attempt)
			require.NoError(t, err)
			require.False(t, applied, "cancellation after opening the root wins")
			fresh, err = repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			next := root()
			require.NoError(t, store.BeginReparse(ctx, fresh, next, overrides))
			require.Error(t, store.CancelParse(ctx, fresh, active.Attempt, map[string]any{
				"parse_status": types.ParseStatusCancelled,
			}))
			fresh, err = repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			require.Equal(t, types.ParseStatusPending, fresh.ParseStatus)
			cfg, err := fresh.ProcessOverrides()
			require.NoError(t, err)
			require.Equal(t, &on, cfg.SummaryEnabled)
		})
	}
}

func TestParsePublicationImageCleanupCannotCrossNewRoot(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			ctx := context.Background()
			db := publicationDB(t, backend)
			require.NoError(t, db.AutoMigrate(&types.TaskPendingOp{}))
			id := seedFinalizerKnowledge(t, db)
			seedFinalizerSpan(t, db, id, 1)
			repo := NewKnowledgeRepository(db)
			store := repo.(KnowledgeIndexStore)
			doc, err := repo.GetKnowledgeByID(ctx, 1, id)
			require.NoError(t, err)
			started := make(chan struct{})
			done := make(chan error, 1)
			root := &types.KnowledgeProcessingSpan{
				KnowledgeID: id, Kind: types.SpanKindRoot, SpanID: uuid.NewString(),
				Name: "knowledge_processing", Status: types.SpanStatusRunning,
			}
			removed := false
			err = store.RetireImages(ctx, id, 1, func() {
				// A resource release needs a separate write to the catalog.
				require.NoError(t, db.Model(&types.Knowledge{}).Where("id = ?", id).
					UpdateColumn("updated_at", time.Now().UTC()).Error)
				go func() {
					close(started)
					done <- store.BeginReparse(ctx, doc, root, nil)
				}()
				<-started
				select {
				case result := <-done:
					t.Fatalf("new root opened during resource release: %v", result)
				case <-time.After(50 * time.Millisecond):
				}
				removed = true
			})
			require.NoError(t, err)
			require.True(t, removed)
			require.NoError(t, <-done)
			require.Equal(t, 2, root.Attempt)
			require.NoError(t, store.RetireImages(ctx, id, 1, func() {
				t.Fatal("stale cleanup could remove reused image")
			}))
		})
	}
}
