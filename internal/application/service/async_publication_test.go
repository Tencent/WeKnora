package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestManualSyncFailedEnqueueHonorsConcurrentChanges(t *testing.T) {
	for _, action := range []string{"pause", "settings", "none", "cancel", "accepted"} {
		t.Run(action, func(t *testing.T) {
			f := newSQLiteDataSourceDeleteFixture(t)
			ctx := context.Background()
			svc := &DataSourceService{dsRepo: f.dsRepo, syncLogRepo: f.syncLogRepo, scheduler: f.scheduler}
			var payload types.DataSourceSyncPayload
			queueErr := errors.New("队列不可用")
			svc.taskEnqueuer = generationEnqueueFunc(func(task *asynq.Task) error {
				require.NoError(t, json.Unmarshal(task.Payload(), &payload))
				switch action {
				case "pause":
					require.NoError(t, svc.PauseDataSource(ctx, f.ds.ID))
				case "settings":
					ds, err := f.dsRepo.FindByID(ctx, f.ds.ID)
					require.NoError(t, err)
					ds.SyncSchedule = ""
					ds.Name = "新名称"
					ds.LastSyncCursor = types.JSON(`{"page":7}`)
					require.NoError(t, f.dsRepo.Update(ctx, ds))
				case "accepted":
					log, err := f.syncLogRepo.FindByID(ctx, payload.SyncLogID)
					require.NoError(t, err)
					ok, err := f.syncLogRepo.TouchRunningSync(ctx, log)
					require.NoError(t, err)
					require.True(t, ok)
				case "cancel":
					require.NoError(t, f.db.Model(&types.SyncLog{}).Where("id = ?", payload.SyncLogID).
						Update("status", types.SyncLogStatusCanceled).Error)
				}
				return queueErr
			})
			_, err := svc.ManualSync(ctx, f.ds.ID)
			require.ErrorIs(t, err, queueErr)
			saved, err := f.dsRepo.FindByID(ctx, f.ds.ID)
			require.NoError(t, err)
			log, err := f.syncLogRepo.FindByID(ctx, payload.SyncLogID)
			require.NoError(t, err)
			if action == "accepted" {
				require.Equal(t, types.SyncLogStatusRunning, log.Status)
				require.Nil(t, log.FinishedAt)
				require.Equal(t, types.DataSourceStatusActive, saved.Status)
				return
			}
			if action == "cancel" {
				require.Equal(t, types.SyncLogStatusCanceled, log.Status)
				require.Equal(t, types.DataSourceStatusActive, saved.Status)
				return
			}
			require.Equal(t, types.SyncLogStatusFailed, log.Status)
			require.NotNil(t, log.FinishedAt)
			switch action {
			case "pause":
				require.Equal(t, types.DataSourceStatusPaused, saved.Status)
				require.Zero(t, f.scheduler.EntryCount())
			case "settings":
				require.Empty(t, saved.SyncSchedule)
				require.Equal(t, "新名称", saved.Name)
				require.JSONEq(t, `{"page":7}`, string(saved.LastSyncCursor))
			case "none":
				require.Equal(t, types.DataSourceStatusError, saved.Status)
				require.Contains(t, saved.ErrorMessage, queueErr.Error())
			}
		})
	}
}

type lateIndexFailure struct {
	failingIndexEngine
	tracker *attemptTracker
}

func (e *lateIndexFailure) BatchIndex(
	context.Context, embedding.Embedder, []*types.IndexInfo, []types.RetrieverType,
) error {
	e.tracker.latest = []int{2}
	return errors.New("stale attempt failed")
}

func TestProcessChunksIgnoresLateIndexFailure(t *testing.T) {
	tracker := newAttemptTracker(1)
	q := &slotReleaseEnqueuer{}
	svc, repo, kb, ctx := newIndexingHarness(processingKnowledge(), q, tracker)
	engine := &lateIndexFailure{tracker: tracker}
	svc.retrieveEngine = parentChildRetrieveRegistry{engine: engine}
	err := svc.processChunks(withAttempt(ctx, 1), kb, repo.knowledge,
		[]types.ParsedChunk{{Content: "stale", ParentIndex: -1}})
	require.NoError(t, err)
	require.Empty(t, repo.updates)
	require.Zero(t, svc.chunkRepo.(*chunkWriteCountingRepo).deletes)
	require.Zero(t, engine.indexDeletes)
	require.Zero(t, q.postProcess)
}

func TestProcessDocumentPublicationRollback(t *testing.T) {
	for _, table := range []string{"knowledges", "tenants", "task_pending_ops"} {
		t.Run(table, func(t *testing.T) {
			h := newReparseE2EHarness(t)

			doc, _ := h.ingestPDF(uuid.NewString(), "旧版.pdf", "previousuniqueword", "old summary")
			_, err := h.svc.ReparseKnowledge(h.writeCtx(), doc.ID, nil)
			require.NoError(t, err)
			tasks := h.queue.takeTasks(types.TypeDocumentProcess)
			require.Len(t, tasks, 1)
			h.docReader.markdown = "updateduniqueword is considerably longer than the original"
			event := map[string]string{
				"knowledges":       "UPDATE OF storage_size ON knowledges WHEN NEW.storage_size <> OLD.storage_size",
				"tenants":          "UPDATE OF storage_used ON tenants",
				"task_pending_ops": "INSERT ON task_pending_ops",
			}[table]
			require.NoError(t, h.db.Exec("CREATE TRIGGER fail_publish BEFORE "+event+
				" BEGIN SELECT RAISE(ABORT, 'injected publication failure'); END").Error)
			err = h.svc.ProcessDocument(types.WithTaskRetryMetadata(context.Background(), 0, 3), tasks[0])
			require.ErrorContains(t, err, "injected publication failure")
			require.Empty(t, h.queue.takeTasks(types.TypeKnowledgePostProcess))
			var current types.Knowledge
			require.NoError(t, h.db.First(&current, "id = ?", doc.ID).Error)
			require.Equal(t, doc.StorageSize, current.StorageSize)
			require.Equal(t, doc.Description, current.Description)
			var tenant types.Tenant
			require.NoError(t, h.db.First(&tenant, doc.TenantID).Error)
			require.Equal(t, doc.StorageSize, tenant.StorageUsed)
			hits := h.vectorSearchWithModel("embed-4d", "previousuniqueword")
			require.Len(t, hits, 1)
			require.Contains(t, hits[0].Content, "previousuniqueword")
			require.NoError(t, h.db.Exec("DROP TRIGGER fail_publish").Error)
			require.NoError(t, h.svc.ProcessDocument(context.Background(), tasks[0]))
			require.Len(t, h.queue.takeTasks(types.TypeKnowledgePostProcess), 1)
			require.NoError(t, h.svc.ProcessDocument(context.Background(), tasks[0]))
			require.Empty(t, h.queue.takeTasks(types.TypeKnowledgePostProcess))
		})
	}
}

func TestPostProcessHandoffSurvivesQueueFailureAndRestart(t *testing.T) {
	h := newReparseE2EHarness(t)
	doc, _ := h.ingestPDF(uuid.NewString(), "中文手册.pdf", "oldtext", "old summary")
	_, err := h.svc.ReparseKnowledge(h.writeCtx(), doc.ID, nil)
	require.NoError(t, err)
	tasks := h.queue.takeTasks(types.TypeDocumentProcess)
	require.Len(t, tasks, 1)
	h.docReader.markdown = "updatedguide"
	h.svc.task = generationEnqueueFunc(func(*asynq.Task) error { return errors.New("queue unavailable") })
	ctx := context.Background()
	require.NoError(t, h.svc.ProcessDocument(ctx, tasks[0]))
	require.Empty(t, h.queue.takeTasks(types.TypeKnowledgePostProcess))
	// A new process has only the database and the queue. It must ignore the
	// unacknowledged original attempt and dispatch the current one once.
	recovery := HousekeepingService{db: h.db, task: h.queue}
	recovery.rearmPostProcess(ctx)
	require.Empty(t, h.queue.takeTasks(types.TypeKnowledgePostProcess), "publisher still holds the initial lease")
	require.NoError(
		t,
		h.db.Model(&types.TaskPendingOp{}).Where("scope_id = ?", doc.ID).UpdateColumn("claimed_at", nil).Error,
	)
	recovery.rearmPostProcess(ctx)
	recovery.rearmPostProcess(ctx)
	retries := h.queue.takeTasks(types.TypeKnowledgePostProcess)
	require.Len(t, retries, 1)
	var payload types.KnowledgePostProcessPayload
	require.NoError(t, json.Unmarshal(retries[0].Payload(), &payload))
	require.Equal(t, doc.ID, payload.KnowledgeID)
	require.Equal(t, 2, payload.Attempt)
	tracker := h.svc.tracker()
	stage := tracker.BeginStage(ctx, doc.ID, payload.Attempt, types.StagePostProcess, nil)
	require.NotNil(t, stage)
	tracker.FailSpanRetryable(types.WithTaskRetryMetadata(ctx, 3, 3), stage, "COMPLETION_FAILED", "commit failed", nil)
	status, _, _ := rootSpan(t, h.db, doc.ID, payload.Attempt)
	require.Equal(t, types.SpanStatusRunning, status)
	stage = tracker.BeginStage(ctx, doc.ID, payload.Attempt, types.StagePostProcess, nil)
	ok, err := h.svc.repo.CompleteProcessingWithoutSubtasks(ctx, doc.ID, payload.Attempt)
	require.NoError(t, err)
	require.True(t, ok)
	var pending int64
	require.NoError(t, h.db.Model(&types.TaskPendingOp{}).Where("scope_id = ?", doc.ID).Count(&pending).Error)
	require.Zero(t, pending)
	tracker.EndSpan(ctx, stage, nil)
	tracker.FinalizeAttempt(ctx, doc.ID, payload.Attempt, types.SpanStatusDone, nil, "", "")
	status, _, _ = rootSpan(t, h.db, doc.ID, payload.Attempt)
	require.Equal(t, types.SpanStatusDone, status)
}

func TestPostProcessHandoffWaitsForDistinctImages(t *testing.T) {
	h := newReparseE2EHarness(t)
	ctx := h.writeCtx()
	doc := &types.Knowledge{
		ID: uuid.NewString(), TenantID: h.tenant.ID, KnowledgeBaseID: h.kb.ID,
		Type: "file", FileType: "pdf", FileName: "中文图片.pdf", ParseStatus: types.ParseStatusProcessing,
	}
	require.NoError(t, h.db.Create(doc).Error)
	_, attempt, err := h.svc.spanTracker.OpenAttempt(ctx, doc.ID, "")
	require.NoError(t, err)
	ctx = withAttempt(ctx, attempt)
	images := []docparser.StoredImage{{ServingURL: "local://one.png"}, {ServingURL: "local://two.png"}}
	publish := func() {
		require.NoError(t, h.svc.processChunks(ctx, h.kb, doc,
			[]types.ParsedChunk{{Content: "![a](local://one.png) ![b](local://two.png)", ParentIndex: -1}},
			ProcessChunksOptions{EnableMultimodel: true, StoredImages: images}))
	}
	publish()
	tasks := h.queue.takeTasks(types.TypeImageMultimodal)
	require.Len(t, tasks, 2)
	publish()
	require.Empty(t, h.queue.takeTasks(types.TypeImageMultimodal))
	worker := ImageMultimodalService{
		knowledgeRepo: h.svc.repo, taskEnqueuer: h.queue, modelService: h.models,
		kbService: &wikiEnqueueFailureKBService{kb: h.kb}, tenantRepo: h.svc.tenantRepo,
		retrieveEngine: h.svc.retrieveEngine,
	}
	var a, b types.ImageMultimodalPayload
	require.NoError(t, json.Unmarshal(tasks[0].Payload(), &a))
	require.NoError(t, json.Unmarshal(tasks[1].Payload(), &b))
	require.NotZero(t, a.PendingOpID)
	require.NotEqual(t, a.PendingOpID, b.PendingOpID)
	var active types.Chunk
	require.NoError(t, h.db.Where("knowledge_id = ?", doc.ID).Take(&active).Error)
	require.Equal(t, a.ChunkID, active.ID)
	store := h.svc.repo.(repository.KnowledgeIndexStore)
	started, err := store.StartImage(ctx, &a)
	require.NoError(t, err)
	require.True(t, started)
	imageChunks := func(p types.ImageMultimodalPayload) []*types.Chunk {
		return []*types.Chunk{{
			ID: uuid.NewString(), KnowledgeID: doc.ID, KnowledgeBaseID: h.kb.ID, TenantID: doc.TenantID,
			ChunkType: types.ChunkTypeImageOCR, Content: "账单扫描件", ParentChunkID: p.ChunkID, IsEnabled: true,
		}}
	}
	failing := &failingIndexEngine{err: errors.New("vector store unavailable")}
	worker.retrieveEngine = parentChildRetrieveRegistry{engine: failing}
	failed := imageChunks(a)
	require.Error(t, worker.indexChunks(ctx, a, failed, nil, types.JSONMap{}))
	require.Equal(t, []string{failed[0].ID}, failing.retired)
	worker.retrieveEngine = h.svc.retrieveEngine
	require.NoError(t, worker.indexChunks(ctx, a, imageChunks(a), nil, types.JSONMap{}))
	require.NoError(t, worker.indexChunks(ctx, a, imageChunks(a), nil, types.JSONMap{}))
	var count int64
	require.NoError(t, h.db.Model(&types.Chunk{}).Where("chunk_type = ?", types.ChunkTypeImageOCR).Count(&count).Error)
	require.EqualValues(t, 1, count)
	require.NoError(t, worker.checkAndFinalizeAllImages(ctx, a))
	require.Empty(t, h.queue.takeTasks(types.TypeKnowledgePostProcess))
	require.NoError(
		t,
		h.db.Model(&types.TaskPendingOp{}).Where("scope_id = ?", doc.ID).UpdateColumn("claimed_at", nil).Error,
	)
	recovery := HousekeepingService{db: h.db, task: h.queue}
	recovery.rearmPostProcess(ctx)
	retries := h.queue.takeTasks(types.TypeImageMultimodal)
	require.Len(t, retries, 1)
	var replay types.ImageMultimodalPayload
	require.NoError(t, json.Unmarshal(retries[0].Payload(), &replay))
	require.Equal(t, b.PendingOpID, replay.PendingOpID)
	require.Greater(t, replay.ClaimEpoch, b.ClaimEpoch)
	require.NoError(t, worker.checkAndFinalizeAllImages(ctx, b))
	require.Empty(t, h.queue.takeTasks(types.TypeKnowledgePostProcess))
	// The copy at the head of a backed-up queue can take the renewed lease.
	started, err = store.StartImage(ctx, &b)
	require.NoError(t, err)
	require.True(t, started)
	require.Greater(t, b.ClaimEpoch, replay.ClaimEpoch)
	started, err = store.StartImage(ctx, &replay)
	require.NoError(t, err)
	require.False(t, started, "the replay cannot steal an in-flight image")
	require.NoError(t, worker.checkAndFinalizeAllImages(ctx, replay))
	require.Empty(t, h.queue.takeTasks(types.TypeKnowledgePostProcess))
	require.NoError(t, worker.indexChunks(ctx, b, imageChunks(b), nil, types.JSONMap{}))
	require.Len(t, h.queue.takeTasks(types.TypeKnowledgePostProcess), 1)
	_, _, err = h.svc.spanTracker.OpenAttempt(ctx, doc.ID, "", doc)
	require.NoError(t, err)
	require.NoError(t, worker.indexChunks(ctx, b, imageChunks(b), nil, types.JSONMap{}))
	require.NoError(t, h.db.Model(&types.Chunk{}).Where("chunk_type = ?", types.ChunkTypeImageOCR).Count(&count).Error)
	require.EqualValues(t, 2, count)
}

type windowGateStub map[string]bool

func (g windowGateStub) DefersTaskTypeAt(_ context.Context, taskType string, _ time.Time) bool {
	return g[taskType]
}

// While the execution window is closed its enqueuer parks due tasks in asynq's
// scheduled state for hours. Their expired delivery lease is not a lost
// handoff, so the recovery sweep must not replay them into duplicates.
func TestRearmPostProcessLeavesWindowParkedWorkAlone(t *testing.T) {
	h := newReparseE2EHarness(t)
	ctx := h.writeCtx()
	doc := &types.Knowledge{
		ID: uuid.NewString(), TenantID: h.tenant.ID, KnowledgeBaseID: h.kb.ID,
		Type: "file", FileType: "pdf", FileName: "窗口图片.pdf", ParseStatus: types.ParseStatusProcessing,
	}
	require.NoError(t, h.db.Create(doc).Error)
	_, attempt, err := h.svc.spanTracker.OpenAttempt(ctx, doc.ID, "")
	require.NoError(t, err)
	ctx = withAttempt(ctx, attempt)
	images := []docparser.StoredImage{{ServingURL: "local://one.png"}, {ServingURL: "local://two.png"}}
	require.NoError(t, h.svc.processChunks(ctx, h.kb, doc,
		[]types.ParsedChunk{{Content: "![a](local://one.png) ![b](local://two.png)", ParentIndex: -1}},
		ProcessChunksOptions{EnableMultimodel: true, StoredImages: images}))
	require.Len(t, h.queue.takeTasks(types.TypeImageMultimodal), 2)
	require.NoError(t, h.db.Model(&types.TaskPendingOp{}).
		Where("scope_id = ?", doc.ID).UpdateColumn("claimed_at", nil).Error)
	recovery := HousekeepingService{db: h.db, task: h.queue, gate: windowGateStub{types.TypeImageMultimodal: true}}
	recovery.rearmPostProcess(ctx)
	require.Empty(t, h.queue.takeTasks(types.TypeImageMultimodal),
		"work parked for the execution window is not a lost handoff")
	recovery.gate = windowGateStub{}
	recovery.rearmPostProcess(ctx)
	require.Len(t, h.queue.takeTasks(types.TypeImageMultimodal), 2)
}

func TestPostProcessHandoffOldManualProducerCannotSupersedeNewEdit(t *testing.T) {
	h := newReparseE2EHarness(t)
	ctx := h.writeCtx()
	doc := types.Knowledge{
		ID: uuid.NewString(), TenantID: h.tenant.ID, KnowledgeBaseID: h.kb.ID,
		Type: types.KnowledgeTypeManual, ParseStatus: types.ParseStatusPending,
	}
	require.NoError(
		t,
		doc.SetManualMetadata(types.NewManualKnowledgeMetadata("旧版", types.ManualKnowledgeStatusPublish, 1)),
	)
	require.NoError(t, h.db.Create(&doc).Error)
	old := doc
	require.NoError(
		t,
		doc.SetManualMetadata(types.NewManualKnowledgeMetadata("新版", types.ManualKnowledgeStatusPublish, 2)),
	)
	require.NoError(t, h.svc.repo.UpdateKnowledge(ctx, &doc))
	_, err := h.svc.enqueueManualProcessing(ctx, &doc, "新版", true)
	require.NoError(t, err)
	_, err = h.svc.enqueueManualProcessing(ctx, &old, "旧版", true)
	require.ErrorContains(t, err, "revision changed")
	tasks := h.queue.takeTasks(types.TypeManualProcess)
	require.Len(t, tasks, 1)
	var payload types.ManualProcessPayload
	require.NoError(t, json.Unmarshal(tasks[0].Payload(), &payload))
	require.Equal(t, 1, payload.Attempt)
	store := h.svc.repo.(repository.KnowledgeIndexStore)
	allowed, err := store.AllowLegacyPostProcess(ctx, doc.ID, payload.Attempt)
	require.NoError(t, err)
	require.False(t, allowed)
	require.Equal(t, payload.Attempt, h.svc.tracker().LatestAttempt(ctx, doc.ID))
	current, err := h.svc.repo.GetKnowledgeByID(ctx, h.tenant.ID, doc.ID)
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusPending, current.ParseStatus)
}

func TestPostProcessHandoffReplaysPastArchivedTaskID(t *testing.T) {
	opt := asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()}
	client := asynq.NewClient(opt)
	t.Cleanup(func() { _ = client.Close() })
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = inspector.Close() })
	op := types.TaskPendingOp{ID: 42, Payload: []byte(`{"knowledge_id":"doc"}`)}
	require.NoError(t, dispatchPostProcess(client, &op))
	pending, err := inspector.ListPendingTasks(types.QueuePostProcess)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	archived := pending[0].ID
	require.NoError(t, inspector.ArchiveTask(types.QueuePostProcess, archived))
	op.ClaimEpoch++
	require.NoError(t, dispatchPostProcess(client, &op))
	require.NoError(t, dispatchPostProcess(client, &op))
	pending, err = inspector.ListPendingTasks(types.QueuePostProcess)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	require.NotEqual(t, archived, pending[0].ID)
}

func TestParsePublicationExcludesUnpublishedCandidates(t *testing.T) {
	h := newReparseE2EHarness(t)
	doc, _ := h.ingestPDF(uuid.NewString(), "原文.pdf", "visible text", "previous")
	ctx := h.writeCtx()
	engine, err := retriever.CreateRetrieveEngineForKB(ctx, h.svc.retrieveEngine, nil, h.tenant.ID, nil)
	require.NoError(t, err)
	model, err := h.models.GetEmbeddingModel(ctx, h.kb.EmbeddingModelID)
	require.NoError(t, err)
	staged := make([]*types.IndexInfo, 12)
	for i := range staged {
		id := uuid.NewString()
		staged[i] = &types.IndexInfo{
			KnowledgeID: doc.ID, KnowledgeBaseID: doc.KnowledgeBaseID, SourceID: id, ChunkID: id,
			SourceType: types.ChunkSourceType, Content: "staged content", IsEnabled: true,
		}
	}
	require.NoError(t, engine.BatchIndex(ctx, model, staged))
	hits := h.vectorSearchWithModel(h.kb.EmbeddingModelID, "staged content")
	require.Len(t, hits, 1)
	require.Contains(t, hits[0].Content, "visible text")
}

func TestPostProcessHandoffRetiresWithSoftDeletedKB(t *testing.T) {
	h := newReparseE2EHarness(t)
	doc, _ := h.ingestPDF(uuid.NewString(), "guide.pdf", "text", "summary")
	ctx := h.writeCtx()
	_, err := h.svc.ReparseKnowledge(ctx, doc.ID, nil)
	require.NoError(t, err)
	tasks := h.queue.takeTasks(types.TypeDocumentProcess)
	require.Len(t, tasks, 1)
	h.docReader.markdown = "updated"
	require.NoError(t, h.svc.ProcessDocument(ctx, tasks[0]))
	require.Len(t, h.queue.takeTasks(types.TypeKnowledgePostProcess), 1)
	require.NoError(t, h.db.Where("id = ?", doc.KnowledgeBaseID).Delete(&types.KnowledgeBase{}).Error)
	require.NoError(t, h.db.Model(&types.TaskPendingOp{}).Where("scope_id = ?", doc.ID).
		UpdateColumn("claimed_at", nil).Error)
	recovery := HousekeepingService{db: h.db, task: h.queue}
	recovery.rearmPostProcess(ctx)
	require.Empty(t, h.queue.takeTasks(types.TypeKnowledgePostProcess))
	var remaining int64
	require.NoError(t, h.db.Model(&types.TaskPendingOp{}).Where("scope_id = ?", doc.ID).Count(&remaining).Error)
	require.Zero(t, remaining)
}
