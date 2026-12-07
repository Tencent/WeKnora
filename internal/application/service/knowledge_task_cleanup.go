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
	// expensive queue scan for asynq's default 25 attempts. The work is
	// best-effort and the next cancel re-schedules it.
	knowledgeTaskCleanupMaxRetry = 3
)

// knowledgeTaskCleanupTaskID is the deterministic task ID that pins all cleanup
// of one knowledge base to a single queue record. It carries no cursor, so it
// stays the same however many times the same knowledge base is cancelled.
//
// asynq.Unique alone cannot provide this: its lock key is derived from the task
// type and payload, and a resuming run changes the payload (the cursor), so it
// would escape the deduplication. The fixed ID keeps the record identity stable
// while Unique rejects a concurrent enqueue before it reaches the queue.
func knowledgeTaskCleanupTaskID(tenantID uint64, knowledgeBaseID string) string {
	return fmt.Sprintf("knowledge-task-cleanup:%d:%s", tenantID, knowledgeBaseID)
}

// knowledgeTaskCleanupContinuationTaskID is the task ID of a run that resumes
// after cursor.
//
// A continuation cannot reuse knowledgeTaskCleanupTaskID: asynq reserves that ID
// for as long as the current run is active, so the enqueue would come back as a
// conflict and the remaining backlog would be dropped.
func knowledgeTaskCleanupContinuationTaskID(tenantID uint64, knowledgeBaseID, cursor string) string {
	return fmt.Sprintf("knowledge-task-cleanup:%d:%s:after:%s", tenantID, knowledgeBaseID, cursor)
}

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
	if payload.TenantID == 0 || payload.KnowledgeBaseID == "" {
		return fmt.Errorf("invalid knowledge task cleanup scope: %w", asynq.SkipRetry)
	}
	ctx = types.WithExecutionTenant(ctx, payload.TenantID)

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
	s.enqueueKnowledgeTaskCleanupContinuation(ctx, payload.TenantID, payload.KnowledgeBaseID, cursor)
	return nil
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

// enqueueKnowledgeTaskCleanup schedules the queue cleanup of one knowledge base
// from the beginning. Safe to call when there is no enqueuer (Lite-mode tests).
func (s *knowledgeService) enqueueKnowledgeTaskCleanup(
	ctx context.Context, tenantID uint64, knowledgeBaseID string,
) {
	s.enqueueKnowledgeTaskCleanupRun(ctx, tenantID, knowledgeBaseID, "",
		knowledgeTaskCleanupTaskID(tenantID, knowledgeBaseID), true)
}

// enqueueKnowledgeTaskCleanupContinuation schedules the next bounded run of a
// cleanup that did not finish its knowledge base, starting after cursor.
func (s *knowledgeService) enqueueKnowledgeTaskCleanupContinuation(
	ctx context.Context, tenantID uint64, knowledgeBaseID, cursor string,
) {
	s.enqueueKnowledgeTaskCleanupRun(ctx, tenantID, knowledgeBaseID, cursor,
		knowledgeTaskCleanupContinuationTaskID(tenantID, knowledgeBaseID, cursor), false)
}

// enqueueKnowledgeTaskCleanupRun enqueues one cleanup run. unique adds the
// asynq lock that collapses concurrent cancels of the same knowledge base; a
// continuation skips it because the cursor already makes its payload unique and
// a stale lock would silently drop the hand-off.
//
// Every failure is logged and swallowed: the documents are already cancelled,
// and the cleanup only removes queue records whose workers exit at their entry
// guard anyway. A duplicate answer is the deduplication working, not an error.
func (s *knowledgeService) enqueueKnowledgeTaskCleanupRun(
	ctx context.Context, tenantID uint64, knowledgeBaseID, cursor, taskID string, unique bool,
) {
	if s.task == nil || tenantID == 0 || knowledgeBaseID == "" {
		return
	}
	body, err := json.Marshal(types.KnowledgeTaskCleanupPayload{
		TenantID:        tenantID,
		KnowledgeBaseID: knowledgeBaseID,
		Cursor:          cursor,
	})
	if err != nil {
		logger.Warnf(ctx, "CancelKnowledgeParse: marshal cleanup payload for knowledge base %s: %v",
			knowledgeBaseID, err)
		return
	}
	options := []asynq.Option{
		asynq.TaskID(taskID),
		asynq.Queue(types.QueueMaintenance),
		asynq.MaxRetry(knowledgeTaskCleanupMaxRetry),
	}
	if unique {
		options = append(options, asynq.Unique(knowledgeTaskCleanupUniqueTTL))
	}
	if _, err := s.task.Enqueue(asynq.NewTask(types.TypeKnowledgeTaskCleanup, body), options...); err != nil {
		if errors.Is(err, asynq.ErrDuplicateTask) || errors.Is(err, asynq.ErrTaskIDConflict) {
			return
		}
		logger.Warnf(ctx, "CancelKnowledgeParse: enqueue cleanup for knowledge base %s: %v",
			knowledgeBaseID, err)
	}
}
