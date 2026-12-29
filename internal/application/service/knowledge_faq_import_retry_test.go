package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type faqImportTenantLookup struct {
	interfaces.TenantRepository
	err error
}

func (r *faqImportTenantLookup) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	if r.err != nil {
		return nil, r.err
	}
	return &types.Tenant{ID: id}, nil
}

func TestFAQImportRetriesTenantLookupFailure(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		t.Run(fmt.Sprintf("dry_run=%t", dryRun), func(t *testing.T) {
			f := newFAQWriteFixture(t)
			f.svc.redisClient = redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
			t.Cleanup(func() { _ = f.svc.redisClient.Close() })
			lookupErr := errors.New("database temporarily unavailable")
			tenants := &faqImportTenantLookup{err: lookupErr}
			f.svc.tenantRepo = tenants
			payload := types.FAQImportPayload{
				TenantID: 7, KBID: "kb", KnowledgeID: "faq", TaskID: "task",
				InstanceID: "instance", Mode: types.FAQBatchModeReplace, DryRun: dryRun,
				Entries: []types.FAQEntryPayload{{
					StandardQuestion: "How do I reset my password?",
					Answers:          []string{"Use the reset link."},
				}},
			}
			pending := &types.FAQImportProgress{
				TaskID: payload.TaskID, KBID: payload.KBID, KnowledgeID: payload.KnowledgeID,
				Status: types.FAQImportStatusPending, Total: 1, DryRun: dryRun,
			}
			running := &runningFAQImportInfo{TaskID: payload.TaskID, InstanceID: payload.InstanceID}
			ctx := types.WithExecutionTenant(context.Background(), payload.TenantID)
			require.NoError(t, f.svc.saveFAQImportProgress(ctx, pending))
			require.NoError(t, f.svc.setRunningFAQImportInfo(ctx, payload.KBID, running))
			task := asynq.NewTask(types.TypeFAQImport, mustWriteJSON(t, payload))

			err := f.svc.ProcessFAQImport(ctx, task)
			if err == nil {
				t.Fatal("tenant lookup failure was acknowledged as success")
			}
			require.ErrorIs(t, err, lookupErr)
			require.NotErrorIs(t, err, asynq.SkipRetry)
			progress, err := f.svc.GetFAQImportProgress(ctx, payload.TaskID)
			require.NoError(t, err)
			require.Equal(t, pending, progress)
			lock, err := f.svc.getRunningFAQImportInfo(ctx, payload.KBID)
			require.NoError(t, err)
			require.Equal(t, running, lock)
			require.Zero(t, f.chunks.writes)

			if dryRun {
				// Retry the same task after the dependency recovers. The real
				// validation/finalization path must complete and release its lock.
				tenants.err = nil
				require.NoError(t, f.svc.ProcessFAQImport(ctx, task))
				progress, err = f.svc.GetFAQImportProgress(ctx, payload.TaskID)
				require.NoError(t, err)
				require.Equal(t, types.FAQImportStatusCompleted, progress.Status)
				require.Equal(t, 1, progress.SuccessCount)
				require.Equal(t, 100, progress.Progress)
				lock, err = f.svc.getRunningFAQImportInfo(ctx, payload.KBID)
				require.NoError(t, err)
				require.Nil(t, lock)
			}
		})
	}
}

func TestFAQImportDoesNotRetryDeletedTenant(t *testing.T) {
	f := newFAQWriteFixture(t)
	f.svc.tenantRepo = &faqImportTenantLookup{err: fmt.Errorf("lookup: %w", repository.ErrTenantNotFound)}
	payload := types.FAQImportPayload{TenantID: 7, KBID: "kb", KnowledgeID: "faq", TaskID: "task"}
	err := f.svc.ProcessFAQImport(context.Background(), asynq.NewTask(types.TypeFAQImport, mustWriteJSON(t, payload)))
	require.ErrorIs(t, err, asynq.SkipRetry)
	require.Zero(t, f.chunks.writes)
}

func TestFAQImportTargetGoneBeforeDelivery(t *testing.T) {
	for _, lite := range []bool{false, true} {
		t.Run(fmt.Sprintf("lite=%t", lite), func(t *testing.T) {
			f := newFAQAdmissionFixture(t)
			if lite {
				f.svc.redisClient = nil
			}
			f.svc.fileSvc = &faqEntryLoadFiles{}
			accepted := f.enqueue(t, "reused", 1)
			var p types.FAQImportPayload
			require.NoError(t, json.Unmarshal(accepted.Payload(), &p))
			p.Entries, p.EntriesURL = nil, filepath.Join(t.TempDir(), "entries.json")
			require.NoError(t, os.WriteFile(p.EntriesURL, []byte("[]"), 0o600))
			require.NoError(t, f.db.Where("id = ?", p.KnowledgeID).Delete(&types.Knowledge{}).Error)
			run := func(payload types.FAQImportPayload) {
				err := f.svc.ProcessFAQImport(f.ctx, asynq.NewTask(types.TypeFAQImport, mustWriteJSON(t, payload)))
				require.ErrorIs(t, err, asynq.SkipRetry)
			}
			stale := p
			stale.InstanceID = "previous"
			run(stale)
			require.FileExists(t, p.EntriesURL)
			lock, err := f.svc.getRunningFAQImportInfo(f.ctx, p.KBID)
			require.NoError(t, err)
			require.NotNil(t, lock)
			require.Equal(t, p.InstanceID, lock.InstanceID)
			run(p)
			progress, err := f.svc.GetFAQImportProgress(f.ctx, p.TaskID)
			require.NoError(t, err)
			require.Equal(t, types.FAQImportStatusFailed, progress.Status)
			lock, err = f.svc.getRunningFAQImportInfo(f.ctx, p.KBID)
			require.NoError(t, err)
			require.Nil(t, lock)
			require.NoFileExists(t, p.EntriesURL)
			require.Zero(t, f.chunks.writes)
		})
	}
}

type countingErrorEmbedder struct {
	parentChildEmbedder
	err   error
	calls atomic.Int32
}

func (e *countingErrorEmbedder) BatchEmbedWithPool(
	_ context.Context, _ embedding.Embedder, _ []string,
) ([][]float32, error) {
	e.calls.Add(1)
	return nil, e.err
}

type vectorSaveStubRepo struct {
	interfaces.RetrieveEngineRepository
	retired []string
}

func (r *vectorSaveStubRepo) Support() []types.RetrieverType {
	return []types.RetrieverType{types.VectorRetrieverType}
}

func (r *vectorSaveStubRepo) EstimateStorageSize(
	context.Context, []*types.IndexInfo, map[string]any,
) int64 {
	return 0
}

func (r *vectorSaveStubRepo) BatchSave(context.Context, []*types.IndexInfo, map[string]any) error {
	return nil
}

func (r *vectorSaveStubRepo) DeleteByChunkIDList(_ context.Context, ids []string, _ int, _ string) error {
	r.retired = append(r.retired, ids...)
	return nil
}

type faqImportEmbedRunResult struct {
	err           error
	progress      *types.FAQImportProgress
	lock          *runningFAQImportInfo
	entriesPath   string
	calls         int32
	remainingRows int64
	retiredIDs    []string
}

type disappearingFAQRepo struct {
	interfaces.KnowledgeRepository
	remove func() error
}

func (r *disappearingFAQRepo) GetKnowledgeByID(
	ctx context.Context, tenant uint64, id string,
) (*types.Knowledge, error) {
	row, err := r.KnowledgeRepository.GetKnowledgeByID(ctx, tenant, id)
	if err == nil && r.remove != nil {
		err = r.remove()
		r.remove = nil
	}
	return row, err
}

func runFAQImportAttempt(
	t *testing.T, mode string, embedErr error, entries []types.FAQEntryPayload, disappear bool,
) faqImportEmbedRunResult {
	t.Helper()
	f := newFAQWriteFixture(t)
	if disappear {
		f.svc.repo = &disappearingFAQRepo{KnowledgeRepository: f.svc.repo, remove: func() error {
			return f.db.Where("id = ?", "faq").Delete(&types.Knowledge{}).Error
		}}
	}
	sqlDB, err := f.db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, f.db.Where("id = ?", "one").Delete(&types.Chunk{}).Error)

	f.svc.tenantRepo = &processSyncTenantRepo{tenant: &types.Tenant{ID: 7}}
	f.svc.fileSvc = &faqEntryLoadFiles{}
	f.svc.chunkService = &chunkService{
		chunkRepository: f.chunks,
		knowledgeRepo:   f.svc.repo,
		kbRepository:    &imageReaderKBRepo{kb: f.kb},
	}

	embedder := &countingErrorEmbedder{err: embedErr}
	f.svc.modelService = parentChildModelService{embedder: embedder}
	stubRepo := &vectorSaveStubRepo{}
	hybridEngine := retriever.NewKVHybridRetrieveEngine(stubRepo, types.PostgresRetrieverEngineType)
	f.svc.retrieveEngine = &fakeFanoutRegistry{
		byStore: map[string]interfaces.RetrieveEngineService{*f.kb.VectorStoreID: hybridEngine},
	}

	entriesBytes, err := json.Marshal(entries)
	require.NoError(t, err)
	entriesPath := filepath.Join(t.TempDir(), "entries.json")
	require.NoError(t, os.WriteFile(entriesPath, entriesBytes, 0o600))

	payload := types.FAQImportPayload{
		TenantID: 7, KBID: "kb", KnowledgeID: "faq", TaskID: "embed-fail",
		InstanceID: "inst-1", EnqueuedAt: 100, Mode: mode,
		EntriesURL: entriesPath, EntryCount: len(entries),
	}
	pending := &types.FAQImportProgress{
		TaskID: payload.TaskID, KBID: payload.KBID, KnowledgeID: payload.KnowledgeID,
		Status: types.FAQImportStatusPending, Total: len(entries),
	}
	running := &runningFAQImportInfo{
		TaskID: payload.TaskID, InstanceID: payload.InstanceID, EnqueuedAt: payload.EnqueuedAt,
	}

	redisClient := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { require.NoError(t, redisClient.Close()) })
	f.svc.redisClient = redisClient
	require.NoError(t, f.svc.saveFAQImportProgress(f.ctx, pending))
	require.NoError(t, f.svc.setRunningFAQImportInfo(f.ctx, payload.KBID, running))

	worker := asynq.NewServerFromRedisClient(redisClient, asynq.Config{
		Concurrency: 1, TaskCheckInterval: 10 * time.Millisecond,
		DelayedTaskCheckInterval: time.Hour, ShutdownTimeout: time.Second, LogLevel: asynq.FatalLevel,
		RetryDelayFunc: func(int, error, *asynq.Task) time.Duration { return time.Hour },
	})
	result := make(chan error, 1)
	require.NoError(t, worker.Start(asynq.HandlerFunc(func(ctx context.Context, task *asynq.Task) error {
		processErr := f.svc.ProcessFAQImport(ctx, task)
		result <- processErr
		return processErr
	})))
	t.Cleanup(worker.Shutdown)

	client := asynq.NewClientFromRedisClient(redisClient)
	_, err = client.Enqueue(asynq.NewTask(types.TypeFAQImport, mustWriteJSON(t, payload)), asynq.MaxRetry(3))
	require.NoError(t, err)

	var processErr error
	select {
	case processErr = <-result:
	case <-time.After(10 * time.Second):
		t.Fatal("FAQ import worker did not return")
	}

	progress, err := f.svc.GetFAQImportProgress(f.ctx, payload.TaskID)
	require.NoError(t, err)
	lock, err := f.svc.getRunningFAQImportInfo(f.ctx, payload.KBID)
	require.NoError(t, err)
	if disappear {
		var active int64
		require.NoError(t, f.db.Model(&types.Knowledge{}).Where("knowledge_base_id = ?", "kb").Count(&active).Error)
		require.Zero(t, active, "the import must not recreate a deleted FAQ container")
	}
	var remaining int64
	require.NoError(t, f.db.Model(&types.Chunk{}).Where("knowledge_id = ?", "faq").Count(&remaining).Error)
	return faqImportEmbedRunResult{
		err:           processErr,
		progress:      progress,
		lock:          lock,
		entriesPath:   entriesPath,
		calls:         embedder.calls.Load(),
		remainingRows: remaining,
		retiredIDs:    stubRepo.retired,
	}
}

func TestFAQImportPermanentEmbeddingErrorSkipsRetryAndFinalizes(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
	}{
		{name: "410 gone", statusCode: http.StatusGone, body: "model retired"},
		{name: "404 not found", statusCode: http.StatusNotFound, body: "model not found"},
		{name: "401 unauthorized", statusCode: http.StatusUnauthorized, body: "invalid api key"},
	}

	// Include 1 invalid entry alongside 2 valid entries to verify failed
	// progress preserves the actual processed checkpoint (1, not len(valid)).
	entries := []types.FAQEntryPayload{
		{StandardQuestion: "", Answers: []string{"missing question"}},
		{StandardQuestion: "How do I reset my password?", Answers: []string{"Use the reset link."}, TagID: 11},
		{StandardQuestion: "Where are invoices stored?", Answers: []string{"In Billing settings."}, TagID: 11},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			httpFailure := &api.HTTPError{StatusCode: tc.statusCode, Body: tc.body}
			res := runFAQImportAttempt(t, types.FAQBatchModeAppend, httpFailure, entries, false)

			require.ErrorIs(t, res.err, asynq.SkipRetry)
			require.ErrorIs(t, res.err, retriever.ErrPermanentEmbedding)
			var gotHTTP *api.HTTPError
			require.ErrorAs(t, res.err, &gotHTTP)
			require.Equal(t, tc.statusCode, gotHTTP.StatusCode)
			require.Equal(t, int32(1), res.calls, "permanent error must stop after a single embedding attempt")

			require.Equal(t, types.FAQImportStatusFailed, res.progress.Status)
			require.Equal(t, 1, res.progress.Processed, "failed progress must not over-report unindexed valid entries")
			require.Contains(t, res.progress.Error, tc.body)
			require.Nil(t, res.lock, "KB running lock must be released on permanent failure")
			require.Zero(t, res.remainingRows, "failed batch SQL chunks must be rolled back")
			require.Len(t, res.retiredIDs, 2, "failed batch partial indices must be rolled back")
			_, statErr := os.Stat(res.entriesPath)
			require.ErrorIs(t, statErr, os.ErrNotExist, "staged entries file must be deleted")
		})
	}
}

func TestFAQImportTransientEmbeddingErrorRetriesWithoutFinalizing(t *testing.T) {
	entries := []types.FAQEntryPayload{{
		StandardQuestion: "How do I reset my password?",
		Answers:          []string{"Use the reset link."},
		TagID:            11,
	}}
	for _, statusCode := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprintf("http_%d", statusCode), func(t *testing.T) {
			httpFailure := &api.HTTPError{StatusCode: statusCode, Body: "temporary outage"}
			res := runFAQImportAttempt(t, types.FAQBatchModeAppend, httpFailure, entries, false)

			require.Error(t, res.err)
			require.NotErrorIs(t, res.err, asynq.SkipRetry)
			require.NotErrorIs(t, res.err, retriever.ErrPermanentEmbedding)
			require.Greater(t, res.calls, int32(1), "transient error must exhaust inner embedding backoff")

			require.NotEqual(t, types.FAQImportStatusFailed, res.progress.Status)
			require.NotNil(t, res.lock, "KB running lock must stay held while retries remain")
			require.Zero(t, res.remainingRows, "failed batch SQL chunks must be rolled back")
			require.Len(t, res.retiredIDs, 1, "failed batch partial indices must be rolled back")
			_, statErr := os.Stat(res.entriesPath)
			require.NoError(t, statErr, "staged entries file must remain for upcoming retries")
		})
	}
}

func TestFAQReplaceDocumentGoneSettlesImport(t *testing.T) {
	entries := []types.FAQEntryPayload{{StandardQuestion: "Question?", Answers: []string{"Answer"}, TagID: 11}}
	res := runFAQImportAttempt(t, types.FAQBatchModeReplace, nil, entries, true)
	require.ErrorIs(t, res.err, repository.ErrKnowledgeNotFound)
	require.ErrorIs(t, res.err, asynq.SkipRetry)
	require.Equal(t, types.FAQImportStatusFailed, res.progress.Status)
	require.Nil(t, res.lock)
	require.NoFileExists(t, res.entriesPath)
	require.Zero(t, res.calls)
}
