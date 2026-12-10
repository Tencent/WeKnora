package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// deletedKnowledgeRepo stands in for a knowledge row that no longer exists:
// every lookup path returns the configured error, and the subtask slot release
// the extract worker performs on exit is recorded instead of persisted.
type deletedKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	err       error
	finalized int
}

func (r *deletedKnowledgeRepo) GetKnowledgeByID(
	context.Context, uint64, string,
) (*types.Knowledge, error) {
	return nil, r.err
}

func (r *deletedKnowledgeRepo) GetKnowledgeByIDOnly(context.Context, string) (*types.Knowledge, error) {
	return nil, r.err
}

func (r *deletedKnowledgeRepo) FinalizeSubtask(context.Context, string, int) (int, bool, error) {
	r.finalized++
	return 0, false, nil
}

// lookupOnlyKnowledgeRepo returns a fixed row, used where a deleted document is
// not the case under test.
type lookupOnlyKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	knowledge *types.Knowledge
}

func (r *lookupOnlyKnowledgeRepo) GetKnowledgeByIDOnly(context.Context, string) (*types.Knowledge, error) {
	return r.knowledge, nil
}

// countingChunkRepo records chunk reads, so a skipped extract can assert it
// never touched the chunk store.
type countingChunkRepo struct {
	interfaces.ChunkRepository
	calls int
}

func (r *countingChunkRepo) GetChunkByID(context.Context, uint64, string) (*types.Chunk, error) {
	r.calls++
	return nil, repository.ErrChunkNotFound
}

// recordingSpanTracker captures the output map of every closed subspan.
type recordingSpanTracker struct {
	noopSpanTracker
	ended []types.JSONMap
}

func (t *recordingSpanTracker) BeginSubSpan(
	_ context.Context, _ *Span, name, _ string, _ types.JSONMap,
) *Span {
	return &Span{Name: name}
}

func (t *recordingSpanTracker) EndSpan(_ context.Context, _ *Span, out types.JSONMap) {
	t.ended = append(t.ended, out)
}

func TestGraphExtractSkipsWhenKnowledgeMissing(t *testing.T) {
	payload, err := json.Marshal(types.ExtractChunkPayload{
		TenantID: 7, KnowledgeID: "doc", ChunkID: "chunk",
	})
	require.NoError(t, err)
	repo := &deletedKnowledgeRepo{err: repository.ErrKnowledgeNotFound}
	chunks := &countingChunkRepo{}
	svc := &ChunkExtractService{knowledgeRepo: repo, chunkRepo: chunks}

	task := asynq.NewTask(types.TypeChunkExtract, payload)

	require.NoError(t, svc.Handle(context.Background(), task))
	// A deleted parent must finish the task and still release its slot, without
	// paying for the chunk lookup that can only fail behind it.
	require.Equal(t, 1, repo.finalized)
	require.Zero(t, chunks.calls)
}

func TestGraphExtractReturnsErrorOnLookupFailure(t *testing.T) {
	payload, err := json.Marshal(types.ExtractChunkPayload{
		TenantID: 7, KnowledgeID: "doc", ChunkID: "chunk",
	})
	require.NoError(t, err)
	dbErr := errors.New("database unavailable")
	chunks := &countingChunkRepo{}
	svc := &ChunkExtractService{
		knowledgeRepo: &deletedKnowledgeRepo{err: fmt.Errorf("lookup: %w", dbErr)},
		chunkRepo:     chunks,
	}

	task := asynq.NewTask(types.TypeChunkExtract, payload)

	// A transient lookup failure stays retryable, and the chunk store is not
	// touched while the parent row is still unknown.
	require.ErrorIs(t, svc.Handle(context.Background(), task), dbErr)
	require.Zero(t, chunks.calls)
}

func knowledgePostProcessTask(t *testing.T, knowledgeID string) *asynq.Task {
	t.Helper()
	payload, err := json.Marshal(types.KnowledgePostProcessPayload{
		TenantID: 7, KnowledgeID: knowledgeID, KnowledgeBaseID: "kb",
	})
	require.NoError(t, err)
	return asynq.NewTask(types.TypeKnowledgePostProcess, payload)
}

func TestPostProcessAbortsWhenKnowledgeMissing(t *testing.T) {
	queue := &orphanTaskEnqueuer{}
	svc := &KnowledgePostProcessService{
		knowledgeRepo: &deletedKnowledgeRepo{err: repository.ErrKnowledgeNotFound},
		taskEnqueuer:  queue,
	}

	require.NoError(t, svc.Handle(context.Background(), knowledgePostProcessTask(t, "missing")))
	require.Empty(t, queue.enqueued, "a deleted document must not schedule further work")
}

func TestPostProcessAbortsWhenKnowledgeBaseMissing(t *testing.T) {
	knowledge := &types.Knowledge{
		ID: "doc", TenantID: 7, KnowledgeBaseID: "kb", ParseStatus: types.ParseStatusProcessing,
	}

	t.Run("not found error", func(t *testing.T) {
		queue := &orphanTaskEnqueuer{}
		svc := &KnowledgePostProcessService{
			knowledgeRepo: &lookupOnlyKnowledgeRepo{knowledge: knowledge},
			kbService:     &orphanKBService{err: repository.ErrKnowledgeBaseNotFound},
			taskEnqueuer:  queue,
		}

		require.NoError(t, svc.Handle(context.Background(), knowledgePostProcessTask(t, "doc")))
		require.Empty(t, queue.enqueued, "a deleted knowledge base must not schedule further work")
	})

	// A repository reporting the miss as (nil, nil) must not wrap a nil error.
	t.Run("nil row without error", func(t *testing.T) {
		svc := &KnowledgePostProcessService{
			knowledgeRepo: &lookupOnlyKnowledgeRepo{knowledge: knowledge},
			kbService:     &orphanKBService{},
		}

		require.NoError(t, svc.Handle(context.Background(), knowledgePostProcessTask(t, "doc")))
	})

	t.Run("database failure stays retryable", func(t *testing.T) {
		dbErr := errors.New("database unavailable")
		svc := &KnowledgePostProcessService{
			knowledgeRepo: &lookupOnlyKnowledgeRepo{knowledge: knowledge},
			kbService:     &orphanKBService{err: dbErr},
		}

		require.ErrorIs(t, svc.Handle(context.Background(), knowledgePostProcessTask(t, "doc")), dbErr)
	})
}

func TestAutoTagSkipsWhenKnowledgeMissing(t *testing.T) {
	payload, err := json.Marshal(types.KnowledgeAutoTagPayload{
		TenantID: 7, KnowledgeID: "doc", KnowledgeBaseID: "kb", Attempt: 1,
	})
	require.NoError(t, err)
	tracker := &recordingSpanTracker{}
	svc := &KnowledgeAutoTagService{
		knowledgeRepo: &deletedKnowledgeRepo{err: repository.ErrKnowledgeNotFound},
		spanTracker:   tracker,
	}

	require.NoError(t, svc.Handle(context.Background(), asynq.NewTask(types.TypeKnowledgeAutoTag, payload)))
	require.Len(t, tracker.ended, 1)
	require.Equal(t, "knowledge_not_found", tracker.ended[0]["skipped"])
}

func TestValidateProcessingKnowledgeRejectsCancelled(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   string
		terminal bool
	}{
		{name: "cancelled", status: types.ParseStatusCancelled, terminal: true},
		{name: "deleting", status: types.ParseStatusDeleting, terminal: true},
		{name: "processing", status: types.ParseStatusProcessing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			knowledge := &types.Knowledge{
				ID: "doc", TenantID: 7, KnowledgeBaseID: "kb", ParseStatus: tc.status,
			}

			err := validateProcessingKnowledge(knowledge, 7, "kb", "doc")

			if tc.terminal {
				require.ErrorIs(t, err, asynq.SkipRetry)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestKnowledgeListReembedSkipsDeletedKnowledge(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))

	svc := &knowledgeService{repo: &deletedKnowledgeRepo{err: repository.ErrKnowledgeNotFound}}
	require.NoError(t, svc.reembedKnowledge(ctx, "missing"))

	dbErr := errors.New("database unavailable")
	svc = &knowledgeService{repo: &deletedKnowledgeRepo{err: dbErr}}
	require.ErrorIs(t, svc.reembedKnowledge(ctx, "doc"), dbErr)
}

func TestSaveFAQImportResultSkipsDeletedKnowledge(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	payload := &types.FAQImportPayload{TenantID: 7, KnowledgeID: "missing", KBID: "kb"}
	progress := &types.FAQImportProgress{}

	svc := &knowledgeService{repo: &deletedKnowledgeRepo{err: repository.ErrKnowledgeNotFound}}
	require.NoError(t, svc.saveFAQImportResultToDatabase(ctx, payload, progress, 1))

	dbErr := errors.New("database unavailable")
	svc = &knowledgeService{repo: &deletedKnowledgeRepo{err: dbErr}}
	require.ErrorIs(t, svc.saveFAQImportResultToDatabase(ctx, payload, progress, 1), dbErr)
}
