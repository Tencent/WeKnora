package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// TaskInspector abstracts queue inspection / cancellation against the
// task backend. It is best-effort: implementations may scan a finite
// number of tasks per call and return whatever count they could
// affect. Lite mode (no Redis) ships a no-op implementation because
// SyncTaskExecutor dispatches inline goroutines that cannot be
// dequeued before they start.
//
// Use cases today: user-initiated cancel of an in-progress knowledge
// parse, which must remove downstream multimodal / post-process /
// question / summary tasks already enqueued against the same
// knowledge_id, plus signal active workers to stop at their next
// checkpoint.
type TaskInspector interface {
	// CancelTasksForKnowledge removes pending/scheduled/retry tasks
	// whose payload references the given knowledge ID, and signals
	// active workers running such tasks to stop. Returns rough
	// counts of (deletedFromQueue, activeCancelled) for observability.
	// Errors are returned but callers should treat the operation as
	// best-effort: the row-level abort flag remains the source of
	// truth, this just prevents wasted work.
	CancelTasksForKnowledge(ctx context.Context, knowledgeID string) (deleted int, cancelled int, err error)

	// HasQueuedTasksForKnowledge reports whether any pending / scheduled
	// / retry / active task referencing the given knowledge ID still
	// lives in the queue backend. It is the read-only counterpart of
	// CancelTasksForKnowledge: it tells a genuinely orphaned row (no task
	// anywhere) from one whose enrichment subtasks are merely backlogged
	// behind a busy queue (no span heartbeat yet because no worker has
	// picked them up).
	//
	// Best-effort and short-circuiting: it returns true as soon as the
	// first match is seen. On backend error it returns (false, err);
	// callers decide the fail-safe direction. Lite mode (no Redis)
	// always returns false — inline executors never queue, so the
	// span/updated_at checks remain authoritative there.
	HasQueuedTasksForKnowledge(ctx context.Context, knowledgeID string) (bool, error)

	// QueuedKnowledgeIDs returns every knowledge ID that a pending /
	// scheduled / retry / active task of those same types references, in
	// one pass over the queues — for answering many documents at once
	// where HasQueuedTasksForKnowledge would rescan per document. Unlike
	// that probe it returns list errors instead of reading them as "no
	// match". Lite mode returns an empty set.
	QueuedKnowledgeIDs(ctx context.Context) (map[string]struct{}, error)

	// HasQueuedDeleteTasksForKnowledge reports whether any pending /
	// scheduled / retry / active knowledge:list_delete task still covers
	// the given knowledge ID. The delete sweep calls it before recovering
	// a stranded "deleting" row: the delete task is enqueued with a batch
	// payload (knowledge_ids list) that the per-parse matcher above cannot
	// see, so without this probe the sweep could not tell a stranded delete
	// from one that is merely backlogged behind a busy maintenance queue.
	//
	// Same fail-safe contract: (false, err) on backend error, callers defer;
	// Lite mode always returns false — inline deletes never queue.
	HasQueuedDeleteTasksForKnowledge(ctx context.Context, knowledgeID string) (bool, error)

	// QueueStats returns a read-only depth snapshot for every queue this
	// application enqueues into, for the System Admin runtime dashboard.
	//
	// The `supported` bool reports whether queue inspection is available
	// on the current backend: true in asynq/Redis mode, false in Lite
	// mode (no Redis) where tasks run inline and no queue exists. Callers
	// use it to render an "unavailable in this deployment" state rather
	// than an empty table.
	//
	// Best-effort: a per-queue backend error is logged and that queue is
	// surfaced as a zeroed row (so the full lane set stays visible) rather
	// than failing the whole call.
	QueueStats(ctx context.Context) (stats []types.QueueStat, supported bool, err error)

	// WorkerServerStats returns live asynq server heartbeats across all
	// replicas. The runtime dashboard uses them to aggregate actual cluster
	// capacity and busy workers for each configured pool.
	WorkerServerStats(ctx context.Context) (stats []types.WorkerServerStat, supported bool, err error)
}

// KnowledgeTaskSetCanceller is the optional set-based queue-cleanup capability
// used when several documents are discarded at once (a batch delete, a
// datasource replacement).
//
// It is separate from TaskInspector for the same reason as the KB variant:
// CancelTasksForKnowledge cancels one document per call and rescans every queue
// each time, so cancelling a batch through it costs one full scan per document.
// That is the difference between one scan and thousands once a backlog builds
// up. Backends and test doubles that cannot inspect tasks simply do not
// implement this interface, and callers fall back to the per-document method.
type KnowledgeTaskSetCanceller interface {
	// CancelTasksForKnowledgeIDs removes pending/scheduled/retry tasks for any
	// of the given knowledge IDs in one call (rather than one call per document)
	// and signals matching active workers to stop. It still walks the queue
	// states more than once — draining queued work, snapshotting active work,
	// then sweeping what cancellation pushed back into retry — but that cost is
	// paid once for the whole batch. An empty set is a no-op.
	//
	// Matching is deliberately identical to CancelTasksForKnowledge: the task
	// type must be in the per-knowledge whitelist, and then the payload's
	// singular knowledge_id must be in the set. Two independent guards keep a
	// delete from cancelling itself: its task type is not whitelisted, and its
	// payload uses the plural knowledge_ids field, which is never read here.
	CancelTasksForKnowledgeIDs(
		ctx context.Context,
		knowledgeIDs map[string]struct{},
	) (deleted int, cancelled int, err error)
}

// KnowledgeBaseTaskCanceller is the optional queue-cleanup capability used
// when a knowledge base is deleted. It is separate from TaskInspector so
// lightweight test doubles and queue backends that cannot inspect tasks do
// not need to implement knowledge-base-wide scanning.
type KnowledgeBaseTaskCanceller interface {
	// CancelTasksForKnowledgeBase removes pending/scheduled/retry tasks
	// associated with kbID and signals matching active workers to stop.
	// knowledgeIDs covers batch tasks whose payload references documents but
	// does not carry the parent knowledge-base ID. dataSourceIDs covers sync
	// tasks whose payload only identifies a data source.
	CancelTasksForKnowledgeBase(
		ctx context.Context,
		kbID string,
		knowledgeIDs []string,
		dataSourceIDs []string,
	) (deleted int, cancelled int, err error)
}

// KnowledgeActiveTaskCanceller is the optional capability the cancel API needs
// on its synchronous path: it stops the workers that are running this
// knowledge's tasks right now and touches no queued record.
//
// It is separate from TaskInspector because CancelTasksForKnowledge also drains
// pending / scheduled / retry tasks, and that walk over every queue state is
// what made cancelling a large backlog time out. Leftover queued records are the
// asynchronous cleanup task's job (types.TypeKnowledgeTaskCleanup); a worker
// that picks one up re-reads the cancelled status at its entry guard and exits.
// Backends with no queue (Lite mode) and light test doubles simply do not
// implement this interface, and the cancel path degrades to the row-level flag.
type KnowledgeActiveTaskCanceller interface {
	// CancelActiveTasksForKnowledge sends CancelProcessing to every active task
	// whose payload references knowledgeID, returning how many were signalled.
	// Only the active set is inspected, which is bounded by worker concurrency,
	// so the call stays in the millisecond range regardless of queue depth.
	CancelActiveTasksForKnowledge(ctx context.Context, knowledgeID string) (cancelled int, err error)
}

// KnowledgeActiveTaskSetCanceller is the set form of
// KnowledgeActiveTaskCanceller, for a request that covers many documents at
// once.
//
// It stays a separate optional interface for the same reason as the singular
// one: a batch delete that walked its documents through the per-document call
// would rescan every queue once per document, which is the cost this method
// exists to remove. Backends that cannot inspect tasks keep implementing
// neither.
type KnowledgeActiveTaskSetCanceller interface {
	// CancelActiveTasksForKnowledgeIDs sends CancelProcessing to every active
	// task whose payload references any of knowledgeIDs, returning how many
	// were signalled. Only the active set is inspected, so the call is bounded
	// by worker concurrency rather than by queue depth.
	//
	// Matching is by the single-valued knowledge_id every document-scoped
	// payload carries. A batch task whose payload lists many ids
	// (knowledge:list_delete, knowledge:list_reparse) is therefore NOT matched
	// here: it owns no single document, and treating it as owned would let a
	// cancel cancel the very cleanup that cancel just queued. Those batch tasks
	// are converged by the worker's own entry guard and by the asynchronous
	// cleanup sweep instead.
	//
	// Implementing this interface implies implementing
	// KnowledgeActiveTaskCanceller as well: callers prefer the set form whenever
	// it is available, and fall back to the per-document form otherwise.
	CancelActiveTasksForKnowledgeIDs(
		ctx context.Context, knowledgeIDs map[string]struct{},
	) (cancelled int, err error)
}

// RuntimeTaskInspector is the optional operator surface implemented by queue
// backends that retain inspectable task state. It is separate from
// TaskInspector so Lite mode and light-weight tests do not need to implement
// queue mutations.
type RuntimeTaskInspector interface {
	ListRuntimeTasks(
		ctx context.Context,
		queue string,
		state types.RuntimeTaskState,
		cursor string,
		pageSize int,
	) (page types.RuntimeTaskPage, supported bool, err error)
	GetRuntimeTask(ctx context.Context, queue, taskID string) (task *types.RuntimeTaskInfo, supported bool, err error)
	RunRuntimeTask(ctx context.Context, queue, taskID string) (supported bool, err error)
	DeleteRuntimeTask(ctx context.Context, queue, taskID string) (supported bool, err error)
	// ForceDeleteRuntimeTask removes a queue record without checking the
	// operator-facing AllowedActions. Used when the business row is already
	// gone but a retry/pending task survived (orphan cleanup).
	ForceDeleteRuntimeTask(ctx context.Context, queue, taskID string) (supported bool, err error)
	// PurgeArchivedRuntimeTasks removes every archived (finally-failed) task
	// from one queue in a single call and returns how many records were
	// deleted. It only ever touches the archived (dead-letter) set, so live
	// pending/active/scheduled/retry tasks are never affected. Business state
	// is intentionally left untouched: archived tasks have already had their
	// document status flipped to "failed" on their last retry, mirroring the
	// semantics of deleting archived records one by one.
	PurgeArchivedRuntimeTasks(ctx context.Context, queue string) (deleted int, supported bool, err error)
}
