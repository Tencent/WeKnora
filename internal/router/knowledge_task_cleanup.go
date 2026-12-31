package router

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

var _ interfaces.KnowledgeTaskCleaner = (*asynqTaskInspector)(nil)

type cleanupDocument struct {
	tenant uint64
	id     string
}

type cleanupTargets map[cleanupDocument]int

func (targets cleanupTargets) matches(taskType string, payload []byte) bool {
	// Auto-tag is a best-effort sibling. Including it in the main allowlist
	// would expose parse cancellation for an already completed document.
	if _, ok := taskTypesForKnowledgeCancel[taskType]; !ok &&
		taskType != types.TypeKnowledgeAutoTag && taskType != types.TypeDataTableSummary {
		return false
	}
	var p knowledgeIDProbe
	if json.Unmarshal(payload, &p) != nil || p.Attempt < 0 {
		return false
	}
	limit, ok := targets[cleanupDocument{p.TenantID, p.KnowledgeID}]
	// A metadata edit can enqueue an independent summary refresh for the
	// same attempt after cancellation. Only a confirmed orphan owns it.
	if taskType == types.TypeSummaryGeneration && p.Refresh && limit != 0 {
		return false
	}
	return ok && (limit == 0 || p.Attempt < limit)
}

// One worker per inspector. Concurrent requests share the next scan and never
// mutate the target set already being processed. The database state remains
// authoritative even if the process exits before best-effort cleanup finishes.
type knowledgeCleanupQueue struct {
	mu      sync.Mutex
	running bool
	pending cleanupTargets
	active  []queueTask
}

func (a *asynqTaskInspector) ScheduleKnowledgeCleanup(
	ctx context.Context, tenantID uint64, beforeAttempts map[string]int,
) {
	if a == nil || a.inspector == nil || a.redis == nil || tenantID == 0 {
		return
	}
	targets := make(cleanupTargets, len(beforeAttempts))
	for id, limit := range beforeAttempts {
		if id != "" && limit >= 0 {
			targets[cleanupDocument{tenantID, id}] = limit
		}
	}
	if len(targets) == 0 {
		return
	}
	// Only active lists (bounded by worker concurrency) are read on the
	// request path. Never wait for workers to move to retry here.
	active := a.signalActive(ctx, targets.matches)
	q := &a.cleanup
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pending == nil {
		q.pending = targets
	} else {
		for key, limit := range targets {
			if prev, ok := q.pending[key]; !ok || limit == 0 || (prev != 0 && limit > prev) {
				q.pending[key] = limit
			}
		}
	}
	q.active = append(q.active, active...)
	if !q.running {
		q.running = true
		go a.drainKnowledgeCleanup()
	}
}

func (a *asynqTaskInspector) drainKnowledgeCleanup() {
	q := &a.cleanup
	for {
		q.mu.Lock()
		targets, active := q.pending, q.active
		q.pending, q.active = nil, nil
		if len(targets) == 0 {
			q.running = false
			q.mu.Unlock()
			return
		}
		q.mu.Unlock()

		// The HTTP request may already have ended. A fixed page count per
		// queue/state bounds each pass even under continuous ingestion.
		ctx := context.Background()
		a.deleteCancelledTransitions(ctx, active, targets.matches)
		for _, queue := range queuesScanned {
			for _, state := range a.cancellableTaskStates() {
				if !state.active {
					a.drainKnowledgeState(ctx, queue, state, targets.matches)
				}
			}
		}
	}
}

func (a *asynqTaskInspector) drainKnowledgeState(
	ctx context.Context, queue string, state cancellableTaskState, match taskMatcher,
) {
	key, order := runtimeTaskStateKey(queue, types.RuntimeTaskState(state.name))
	var count int64
	var err error
	if order == runtimeTaskListNewestFirst {
		count, err = a.redis.LLen(ctx, key).Result()
	} else {
		count, err = a.redis.ZCard(ctx, key).Result()
	}
	if err != nil {
		logger.Warnf(ctx, "count %s tasks in %s for cleanup: %v", state.name, queue, err)
		return
	}
	// Work backwards so our own deletions never shift the next page. This
	// also reaches tasks beyond the synchronous inspector's mutation cap.
	for page := (int(count) + listPageSize - 1) / listPageSize; page > 0; page-- {
		tasks, err := state.list(queue, asynq.PageSize(listPageSize), asynq.Page(page))
		if err != nil {
			if !errors.Is(err, asynq.ErrQueueNotFound) {
				logger.Warnf(ctx, "list %s tasks in %s for cleanup: %v", state.name, queue, err)
			}
			return
		}
		for _, task := range tasks {
			if !match(task.Type, task.Payload) {
				continue
			}
			if err := a.inspector.DeleteTask(queue, task.ID); err != nil && !errors.Is(err, asynq.ErrTaskNotFound) {
				logger.Warnf(ctx, "delete stale task %s in %s: %v", task.ID, queue, err)
			}
		}
	}
}
