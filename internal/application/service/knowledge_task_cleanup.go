package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

// The cleanup task is the asynchronous half of the cancel API: the request path
// flips the row and signals running workers, and this task removes the queue
// records the cancelled documents left behind.
//
// Its work is capped by a row count rather than a wall-clock budget. The
// maintenance pool has four fixed slots shared with the user-visible delete
// tasks, so a single run must not be able to hold one for an unbounded time
// however deep the backlog is; what a run leaves behind is handed to a
// continuation task.
const (
	// knowledgeTaskCleanupBatchSize caps how many cancelled documents one run
	// collects. They are all swept by a single queue pass, so the cap bounds the
	// row work, not the queue work.
	knowledgeTaskCleanupBatchSize = 1000
	// knowledgeTaskCleanupUniqueTTL is how long asynq suppresses an identical
	// enqueue, so cancels of the same knowledge base inside that window share
	// one cleanup run.
	knowledgeTaskCleanupUniqueTTL = 10 * time.Minute
	// knowledgeTaskCleanupMaxRetry keeps a failing cleanup from repeating an
	// expensive queue scan for asynq's default 25 attempts. A lost run costs
	// nothing permanent: no record ID is pinned, so the next cancel of the same
	// knowledge base queues a fresh sweep.
	knowledgeTaskCleanupMaxRetry = 3
)

// ProcessKnowledgeTaskCleanup drains the queue records left behind by the
// cancelled documents of one knowledge base.
//
// One run collects at most knowledgeTaskCleanupBatchSize cancelled documents and
// sweeps the queues once for all of them. If more remain, it schedules a
// continuation carrying the cursor of the last document it handled: handing work
// over is not an error, and the continuation must not burn a retry.
//
// Nothing here touches business state, so a failure leaves the documents exactly
// as they are — cancelled.
func (s *knowledgeService) ProcessKnowledgeTaskCleanup(ctx context.Context, t *asynq.Task) error {
	var payload types.KnowledgeTaskCleanupPayload
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal knowledge task cleanup payload: %w", err)
	}
	if payload.TenantID == 0 {
		return fmt.Errorf("invalid knowledge task cleanup tenant: %w", asynq.SkipRetry)
	}
	if payload.KnowledgeBaseID == "" && len(payload.KnowledgeIDs) == 0 {
		return fmt.Errorf("invalid knowledge task cleanup scope: %w", asynq.SkipRetry)
	}
	ctx = types.WithExecutionTenant(ctx, payload.TenantID)

	// An explicit ID list is the orphan purge: the knowledge rows are already
	// gone, so there is nothing to scan by status and no remainder to hand over.
	if len(payload.KnowledgeIDs) > 0 {
		ids := payload.KnowledgeIDs
		s.dequeueKnowledgeTasksForIDs(ctx, ids)
		logger.Infof(ctx, "[TaskCleanup] knowledge_base=%s swept=%d explicit ids",
			payload.KnowledgeBaseID, len(ids))
		return nil
	}

	ids, err := s.repo.ListCancelledKnowledgeIDsAfter(
		ctx, payload.TenantID, payload.KnowledgeBaseID, payload.Cursor, knowledgeTaskCleanupBatchSize,
	)
	if err != nil {
		return fmt.Errorf("list cancelled documents of knowledge base %s: %w", payload.KnowledgeBaseID, err)
	}
	if len(ids) == 0 {
		logger.Infof(ctx, "[TaskCleanup] knowledge_base=%s cursor=%q: nothing left to sweep",
			payload.KnowledgeBaseID, payload.Cursor)
		return nil
	}

	// Statuses were read immediately before this call: a document re-parsed in
	// between keeps its row but loses the parse task this sweep would remove.
	// The window is the length of one queue pass and the damage is a stalled
	// reparse, not data loss, so the sweep stays a single pass on purpose.
	s.dequeueKnowledgeTasksForIDs(ctx, ids)

	cursor := ids[len(ids)-1]
	logger.Infof(ctx, "[TaskCleanup] knowledge_base=%s after=%q swept=%d",
		payload.KnowledgeBaseID, payload.Cursor, len(ids))
	if len(ids) < knowledgeTaskCleanupBatchSize {
		return nil
	}
	// Handing the rest over is part of this run: if the continuation cannot be
	// queued, the rows past the cap would never be swept and returning nil would
	// retire the run as a success. Re-sweeping the rows this run already handled
	// is idempotent, so letting asynq retry is the cheaper mistake.
	return s.enqueueKnowledgeTaskCleanupContinuation(
		ctx, payload.TenantID, payload.KnowledgeBaseID, cursor)
}

// signalActiveCancellation stops the workers currently running this knowledge's
// tasks. Queued records are left alone on purpose: sweeping them is what made
// the cancel API time out, and the cleanup task does it asynchronously.
//
// A backend without a queue (Lite mode) and light test doubles do not implement
// the narrow capability, and have nothing to signal.
func (s *knowledgeService) signalActiveCancellation(ctx context.Context, knowledgeID string) {
	if s.taskInspector == nil {
		return
	}
	canceller, ok := s.taskInspector.(interfaces.KnowledgeActiveTaskCanceller)
	if !ok {
		return
	}
	if _, err := canceller.CancelActiveTasksForKnowledge(ctx, knowledgeID); err != nil {
		logger.Warnf(ctx, "CancelKnowledgeParse: active cancel best-effort failed for %s: %v", knowledgeID, err)
	}
}

// signalActiveCancellationForIDs is the batch form of
// signalActiveCancellation: one queue pass for the whole set instead of one pass
// per document.
//
// The per-document call costs a walk over every queue, so a delete that covers a
// knowledge base paid that walk once per document.
//
// The set capability is preferred even for a single document: the walk costs the
// same either way, and branching on the size made the two backends behave
// differently for one row than for two. A backend that implements only the
// per-document form degrades to the loop below.
func (s *knowledgeService) signalActiveCancellationForIDs(
	ctx context.Context, knowledgeIDs map[string]struct{},
) {
	if s.taskInspector == nil || len(knowledgeIDs) == 0 {
		return
	}
	canceller, ok := s.taskInspector.(interfaces.KnowledgeActiveTaskSetCanceller)
	if !ok {
		// The backend cannot answer for a set; the per-document call is still
		// correct, only slower, and this path is a best-effort signal anyway.
		for knowledgeID := range knowledgeIDs {
			s.signalActiveCancellation(ctx, knowledgeID)
		}
		return
	}
	if _, err := canceller.CancelActiveTasksForKnowledgeIDs(ctx, knowledgeIDs); err != nil {
		logger.Warnf(ctx,
			"CancelKnowledgeParse: batch active cancel best-effort failed for %d knowledge entries: %v",
			len(knowledgeIDs), err)
	}
}

// enqueueKnowledgeTaskCleanup schedules the queue cleanup of one knowledge base
// from the beginning. Safe to call when there is no enqueuer (Lite-mode tests).
func (s *knowledgeService) enqueueKnowledgeTaskCleanup(
	ctx context.Context, tenantID uint64, knowledgeBaseID string,
) {
	// The cancel itself already succeeded, so a queue error here must not fail the
	// request; the next cancel of this knowledge base re-schedules the sweep.
	_ = s.enqueueKnowledgeTaskCleanupRun(ctx, tenantID, knowledgeBaseID, "", true)
}

// ScheduleQueueSweepForKnowledge asks a cleanup task to drop the queue records
// left by arbitrary documents of one tenant. It is what the orphan purge calls
// instead of scanning the queues inside the HTTP request: a large backlog turns
// that scan into thousands of paginated calls, and the request has already
// succeeded by the time the sweep is needed.
//
// knowledgeBaseID may be empty; knowledgeIDs must not be.
//
// The context parameter comes from the interface and is unused: enqueueing takes
// no request-scoped values, and the caller owns the logging. It stays in the
// signature so the service satisfies the interface it is called through.
func (s *knowledgeService) ScheduleQueueSweepForKnowledge(
	_ context.Context, tenantID uint64, knowledgeBaseID string, knowledgeIDs []string,
) error {
	if tenantID == 0 || len(knowledgeIDs) == 0 {
		return fmt.Errorf("schedule queue sweep: tenant=%d ids=%d", tenantID, len(knowledgeIDs))
	}
	return s.enqueueKnowledgeSweepForIDs(tenantID, knowledgeBaseID, knowledgeIDs)
}

// enqueueKnowledgeSweepForIDs queues one cleanup run for an explicit ID list.
// The payload makes it unique among identical purges of the same documents, and
// a duplicate answer means the work is already queued.
func (s *knowledgeService) enqueueKnowledgeSweepForIDs(
	tenantID uint64, knowledgeBaseID string, knowledgeIDs []string,
) error {
	if s.task == nil {
		return nil
	}
	body, err := json.Marshal(types.KnowledgeTaskCleanupPayload{
		TenantID:        tenantID,
		KnowledgeBaseID: knowledgeBaseID,
		KnowledgeIDs:    knowledgeIDs,
	})
	if err != nil {
		return fmt.Errorf("marshal knowledge queue sweep payload: %w", err)
	}
	options := []asynq.Option{
		asynq.Queue(types.QueueMaintenance),
		asynq.MaxRetry(knowledgeTaskCleanupMaxRetry),
		asynq.Unique(knowledgeTaskCleanupUniqueTTL),
	}
	_, err = s.task.Enqueue(asynq.NewTask(types.TypeKnowledgeTaskCleanup, body), options...)
	if err == nil || errors.Is(err, asynq.ErrDuplicateTask) {
		return nil
	}
	// The caller logs this; logging here too printed every failure twice.
	return fmt.Errorf("enqueue knowledge queue sweep for %d documents: %w", len(knowledgeIDs), err)
}

// enqueueKnowledgeTaskCleanupContinuation schedules the next bounded run of a
// cleanup that did not finish its knowledge base, starting after cursor.
func (s *knowledgeService) enqueueKnowledgeTaskCleanupContinuation(
	ctx context.Context, tenantID uint64, knowledgeBaseID, cursor string,
) error {
	return s.enqueueKnowledgeTaskCleanupRun(ctx, tenantID, knowledgeBaseID, cursor, false)
}

// enqueueKnowledgeTaskCleanupRun enqueues one cleanup run. unique adds the
// asynq lock that collapses concurrent cancels of the same knowledge base; a
// continuation skips it because the cursor already makes its payload unique and
// a stale lock would silently drop the hand-off.
//
// A duplicate answer is the deduplication working, not an error; everything
// else is returned so a caller that still owes work (the continuation) lets
// asynq retry instead of dropping the remainder of the backlog.
func (s *knowledgeService) enqueueKnowledgeTaskCleanupRun(
	ctx context.Context, tenantID uint64, knowledgeBaseID, cursor string, unique bool,
) error {
	if s.task == nil || tenantID == 0 || knowledgeBaseID == "" {
		return nil
	}
	body, err := json.Marshal(types.KnowledgeTaskCleanupPayload{
		TenantID:        tenantID,
		KnowledgeBaseID: knowledgeBaseID,
		Cursor:          cursor,
	})
	if err != nil {
		logger.Warnf(ctx, "CancelKnowledgeParse: marshal cleanup payload for knowledge base %s: %v",
			knowledgeBaseID, err)
		return fmt.Errorf("marshal knowledge task cleanup payload for knowledge base %s: %w",
			knowledgeBaseID, err)
	}
	options := []asynq.Option{
		asynq.Queue(types.QueueMaintenance),
		asynq.MaxRetry(knowledgeTaskCleanupMaxRetry),
	}
	if unique {
		options = append(options, asynq.Unique(knowledgeTaskCleanupUniqueTTL))
	}
	// Deliberately no asynq.TaskID: asynq keeps an archived task under its own
	// key for the ninety-day archive retention, so a recorded ID that once
	// failed terminally would reject every later enqueue of this knowledge base
	// with ErrTaskIDConflict long after the run ended. Unique already collapses
	// concurrent enqueues, and a duplicate sweep is harmless anyway.
	_, err = s.task.Enqueue(asynq.NewTask(types.TypeKnowledgeTaskCleanup, body), options...)
	if err == nil || errors.Is(err, asynq.ErrDuplicateTask) {
		return nil
	}
	logger.Warnf(ctx, "CancelKnowledgeParse: enqueue cleanup for knowledge base %s: %v",
		knowledgeBaseID, err)
	return fmt.Errorf("enqueue knowledge task cleanup for knowledge base %s: %w", knowledgeBaseID, err)
}
