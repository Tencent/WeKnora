package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// Pause the first replacement during cleanup, after the source check and before deletion.
// Run a second replacement to completion and then resume the first one.
type replacementCleanupHook struct {
	*reparseModelCatalog
	pause func()
}

func (m *replacementCleanupHook) GetEmbeddingModel(c context.Context, id string) (embedding.Embedder, error) {
	if m.pause != nil {
		next := m.pause
		m.pause = nil
		next()
	}
	return m.reparseModelCatalog.GetEmbeddingModel(c, id)
}

func TestReplaceKnowledgeFileOverlappingCleanup(t *testing.T) {
	h := newReparseE2EHarness(t)
	doc, _ := h.ingestPDF(uuid.NewString(), "original.pdf", "original content", "original")
	require.NoError(t, h.db.Model(doc).Update("profile", &types.KnowledgeProfile{Gist: "previous"}).Error)
	f1, err := bytesToFileHeader([]byte("first replacement"), "first.md")
	require.NoError(t, err)
	f2, err := bytesToFileHeader([]byte("second replacement"), "second.md")
	require.NoError(t, err)
	count := func() int64 {
		var n int64
		require.NoError(t, h.db.Model(&types.Chunk{}).Where("knowledge_id = ?", doc.ID).Count(&n).Error)
		return n
	}
	h.svc.modelService = &replacementCleanupHook{h.models, func() {
		before, err := h.svc.repo.GetKnowledgeByID(context.Background(), doc.TenantID, doc.ID)
		require.NoError(t, err)
		require.Equal(t, "first.md", before.FileName)
		require.Nil(t, before.Profile)
		require.Empty(t, before.Description)
		_, err = h.svc.ReplaceKnowledgeFile(h.writeCtx(), doc.ID, f2, "second.md", nil)
		require.NoError(t, err)
		jobs := h.queue.takeTasks(types.TypeDocumentProcess)
		require.Len(t, jobs, 1)
		require.NoError(t, h.svc.ProcessDocument(context.Background(), jobs[0]))
		pp := h.queue.takeTasks(types.TypeKnowledgePostProcess)
		require.Len(t, pp, 1)
		var p types.KnowledgePostProcessPayload
		require.NoError(t, json.Unmarshal(pp[0].Payload(), &p))
		ok, err := h.svc.repo.CompleteProcessingWithoutSubtasks(context.Background(), doc.ID, p.Attempt)
		require.NoError(t, err)
		require.True(t, ok)
		require.EqualValues(t, 1, count())
		require.Len(t, h.vectorSearchWithModel("embed-4d", "second replacement"), 1)
	}}
	_, err = h.svc.ReplaceKnowledgeFile(h.writeCtx(), doc.ID, f1, "first.md", nil)
	require.Error(t, err)
	d, err := h.svc.repo.GetKnowledgeByID(context.Background(), doc.TenantID, doc.ID)
	require.NoError(t, err)
	require.Equal(t, "second.md", d.FileName)
	require.Equal(t, types.ParseStatusCompleted, d.ParseStatus)
	var tenant types.Tenant
	require.NoError(t, h.db.First(&tenant, h.tenant.ID).Error)
	require.Equal(t, d.StorageSize, tenant.StorageUsed)
	require.EqualValues(t, 1, count(), "a superseded cleanup removed the current document's chunks")
	require.Len(t, h.vectorSearchWithModel("embed-4d", "second replacement"), 1)
}

// A pre-upgrade task with no attempt must respect an existing versioned reparse.
func TestLegacyParseCannotSupersedeReparse(t *testing.T) {
	h := newReparseE2EHarness(t)
	doc, _ := h.ingestPDF(uuid.NewString(), "manual.pdf", "original", "original summary")
	_, err := h.svc.ReparseKnowledge(h.writeCtx(), doc.ID, nil)
	require.NoError(t, err)
	queued := h.queue.takeTasks(types.TypeDocumentProcess)
	require.Len(t, queued, 1)
	var p types.DocumentProcessPayload
	require.NoError(t, json.Unmarshal(queued[0].Payload(), &p))
	current := p.Attempt
	p.Attempt = 0
	legacy, err := json.Marshal(p)
	require.NoError(t, err)
	h.docReader.markdown = "result from the pre-upgrade task"
	require.NoError(t, h.svc.ProcessDocument(context.Background(), asynq.NewTask(types.TypeDocumentProcess, legacy)))
	require.Equal(t, current, h.svc.spanTracker.LatestAttempt(context.Background(), doc.ID))
	h.docReader.markdown = "result from the user requested reparse"
	require.NoError(t, h.svc.ProcessDocument(context.Background(), queued[0]))
	var rows []string
	require.NoError(t, h.db.Model(&types.Chunk{}).Where("knowledge_id = ?", doc.ID).Pluck("content", &rows).Error)
	require.Equal(t, []string{"result from the user requested reparse"}, rows)
}

// The in-memory queue can hold an original delivery and a later replay.
func imagePublicationFixture(t *testing.T) (*reparseE2EHarness, *ImageMultimodalService, *asynq.Task) {
	t.Helper()
	h := newReparseE2EHarness(t)
	ctx := h.writeCtx()
	h.kb.VLMConfig = types.VLMConfig{Enabled: true, ModelID: "fixture"}
	doc := &types.Knowledge{
		ID: uuid.NewString(), TenantID: h.tenant.ID, KnowledgeBaseID: h.kb.ID,
		Type: "file", FileType: "pdf", FileName: "扫描文件.pdf", ParseStatus: types.ParseStatusProcessing,
	}
	require.NoError(t, h.db.Create(doc).Error)
	_, attempt, err := h.svc.spanTracker.OpenAttempt(ctx, doc.ID, "", doc)
	require.NoError(t, err)
	ctx = withAttempt(ctx, attempt)
	chunks := []types.ParsedChunk{{Content: "测试 ![a](local://img/0.png)", ParentIndex: -1}}
	require.NoError(t, h.svc.processChunks(ctx, h.kb, doc, chunks, ProcessChunksOptions{
		EnableMultimodel: true, StoredImages: []docparser.StoredImage{{ServingURL: "local://img/0.png"}},
	}))
	tasks := h.queue.takeTasks(types.TypeImageMultimodal)
	require.Len(t, tasks, 1)
	vision := &attrsFakeVLM{reply: func(string, int) (string, error) {
		return "OCR results with visible text", nil
	}}
	worker := &ImageMultimodalService{
		knowledgeRepo: h.svc.repo, taskEnqueuer: h.queue, modelService: &imagePublicationModels{h.models, vision},
		kbService: &wikiEnqueueFailureKBService{kb: h.kb}, tenantRepo: h.svc.tenantRepo,
		retrieveEngine: h.svc.retrieveEngine, fileSvc: &attrsFileService{body: testPNG(t)},
		spanTracker: h.svc.spanTracker,
	}
	return h, worker, tasks[0]
}

type imagePublicationModels struct {
	*reparseModelCatalog
	vision *attrsFakeVLM
}

func (m *imagePublicationModels) GetVLMModel(context.Context, string) (vlm.VLM, error) {
	return m.vision, nil
}

func TestImagePublicationStopsAfterTerminalIndexError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cause   error
		retries int
	}{
		{"permanent", &api.HTTPError{StatusCode: 400}, 0},
		{"redelivered", errors.New("vector store offline"), 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, worker, task := imagePublicationFixture(t)
			worker.retrieveEngine = parentChildRetrieveRegistry{engine: &failingIndexEngine{err: tc.cause}}
			// Each queue replay resets the broker counter. The durable slot must
			// still bound the number of actual executions.
			ctx := types.WithTaskRetryMetadata(context.Background(), 0, 3)
			for range tc.retries {
				err := worker.Handle(ctx, task)
				require.ErrorIs(t, err, tc.cause)
				require.NotErrorIs(t, err, asynq.SkipRetry)
				require.Empty(t, h.queue.takeTasks(types.TypeKnowledgePostProcess))
			}
			require.ErrorIs(t, worker.Handle(ctx, task), asynq.SkipRetry)
			require.Len(t, h.queue.takeTasks(types.TypeKnowledgePostProcess), 1)
			var chunks []types.Chunk
			require.NoError(t, h.db.Where("index_status = ?", "failed").Find(&chunks).Error)
			require.NotEmpty(t, chunks)
			require.Contains(t, chunks[0].Content, "OCR results")
			require.NoError(t, worker.Handle(ctx, task))
			require.Empty(t, h.queue.takeTasks(types.TypeKnowledgePostProcess))
			var slots int64
			require.NoError(t, h.db.Model(&types.TaskPendingOp{}).Where("op = ?", "image").Count(&slots).Error)
			require.Zero(t, slots)
		})
	}
}

func TestImagePublicationRetriesFailedTransaction(t *testing.T) {
	h, worker, task := imagePublicationFixture(t)
	ctx := types.WithTaskRetryMetadata(context.Background(), 3, 3)
	require.NoError(t, h.db.Exec("CREATE TRIGGER fail_image BEFORE DELETE ON task_pending_ops "+
		"WHEN OLD.op = 'image' BEGIN SELECT RAISE(ABORT, 'temporary SQL error'); END").Error)
	require.ErrorIs(t, worker.Handle(ctx, task), errImagePublication)
	require.Empty(t, h.queue.takeTasks(types.TypeKnowledgePostProcess))
	require.NoError(t, h.db.Exec("DROP TRIGGER fail_image").Error)
	require.NoError(t, worker.Handle(ctx, task))
	require.Len(t, h.queue.takeTasks(types.TypeKnowledgePostProcess), 1)
}

func TestImagePublicationSettlesAfterHandlerDeadline(t *testing.T) {
	h, worker, task := imagePublicationFixture(t)
	var p types.ImageMultimodalPayload
	require.NoError(t, json.Unmarshal(task.Payload(), &p))
	store := h.svc.repo.(repository.KnowledgeIndexStore)
	ctx, cancel := context.WithCancel(h.writeCtx())
	started, err := store.StartImage(ctx, &p)
	cancel()
	require.NoError(t, err)
	require.True(t, started)
	require.NoError(t, worker.checkAndFinalizeAllImages(ctx, p))
	require.Len(t, h.queue.takeTasks(types.TypeKnowledgePostProcess), 1)
}

func TestReparseSurvivesDuplicateURLTouch(t *testing.T) {
	h := newReparseE2EHarness(t)
	for _, kind := range []string{"url", "file_url"} {
		t.Run(kind, func(t *testing.T) {
			ctx := h.writeCtx()
			stale := &types.Knowledge{
				ID: uuid.NewString(), Type: kind, TenantID: h.tenant.ID, KnowledgeBaseID: h.kb.ID,
				Source: "https://example.org/guide", ParseStatus: types.ParseStatusCompleted,
			}
			require.NoError(t, h.db.Create(stale).Error)
			store := h.svc.repo.(repository.KnowledgeIndexStore)
			require.NoError(t, store.BeginReparse(ctx, stale, newParseRoot(stale.ID, ""), nil))
			before := stale.CreatedAt
			_, err := h.svc.touchDuplicateURL(ctx, stale)
			require.Error(t, err)
			current, err := h.svc.repo.GetKnowledgeByID(ctx, stale.TenantID, stale.ID)
			require.NoError(t, err)
			require.Equal(t, types.ParseStatusPending, current.ParseStatus)
			require.True(t, current.CreatedAt.After(before))
		})
	}
}

func TestLegacyImageSkipsFailedKnowledge(t *testing.T) {
	h, worker, task := imagePublicationFixture(t)
	var p types.ImageMultimodalPayload
	require.NoError(t, json.Unmarshal(task.Payload(), &p))

	// Before durable image slots, queued images only had a batch counter.
	p.PendingOpID, p.ClaimEpoch, p.CounterBatch = 0, 0, "legacy"
	ctx := context.Background()
	key := useLiteCounter(t, p.KnowledgeID)
	require.NoError(t, seedMultimodalCounter(ctx, nil, key, p.CounterBatch, 2))
	require.NoError(t, h.db.Where("scope_id = ?", p.KnowledgeID).Delete(&types.TaskPendingOp{}).Error)
	require.NoError(t, h.db.Model(&types.Knowledge{}).Where("id = ?", p.KnowledgeID).
		Update("parse_status", types.ParseStatusFailed).Error)

	err := worker.Handle(ctx, imageMultimodalTask(t, p))
	require.Empty(t, worker.modelService.(*imagePublicationModels).vision.calls,
		"failed document must not call the VLM")
	require.NoError(t, err)
	count, _ := liteCounter(p.KnowledgeID)
	require.EqualValues(t, 1, count, "the skipped image should still release its slot")
}
