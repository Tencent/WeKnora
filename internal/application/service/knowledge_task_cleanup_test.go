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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// cancelPathInspector answers the narrow active-cancel capability and counts
// every full queue sweep, so a test can prove the cancel request path never
// walks all queue states.
type cancelPathInspector struct {
	perKnowledgeSweeps int
	setSweeps          int
	activeSignals      int
	activeKnowledgeIDs []string
	// activeSetSignals counts the batch form of the active cancel, so a test can
	// tell one pass over a document set from one pass per document.
	activeSetSignals int
	activeSetSizes   []int
}

func (i *cancelPathInspector) CancelTasksForKnowledge(
	_ context.Context, _ string,
) (int, int, error) {
	i.perKnowledgeSweeps++
	return 0, 0, nil
}

func (i *cancelPathInspector) CancelTasksForKnowledgeIDs(
	_ context.Context, _ map[string]struct{},
) (int, int, error) {
	i.setSweeps++
	return 0, 0, nil
}

func (i *cancelPathInspector) CancelActiveTasksForKnowledge(
	_ context.Context, knowledgeID string,
) (int, error) {
	i.activeSignals++
	i.activeKnowledgeIDs = append(i.activeKnowledgeIDs, knowledgeID)
	return 1, nil
}

func (i *cancelPathInspector) CancelActiveTasksForKnowledgeIDs(
	_ context.Context, knowledgeIDs map[string]struct{},
) (int, error) {
	i.activeSetSignals++
	i.activeSetSizes = append(i.activeSetSizes, len(knowledgeIDs))
	return len(knowledgeIDs), nil
}

func (i *cancelPathInspector) HasQueuedTasksForKnowledge(context.Context, string) (bool, error) {
	return false, nil
}

func (i *cancelPathInspector) QueuedKnowledgeIDs(context.Context) (map[string]struct{}, error) {
	return map[string]struct{}{}, nil
}

func (i *cancelPathInspector) HasQueuedDeleteTasksForKnowledge(context.Context, string) (bool, error) {
	return false, nil
}

func (i *cancelPathInspector) QueueStats(context.Context) ([]types.QueueStat, bool, error) {
	return nil, false, nil
}

func (i *cancelPathInspector) WorkerServerStats(context.Context) ([]types.WorkerServerStat, bool, error) {
	return nil, false, nil
}

// queuedCleanupTask is one record in the fake queue below.
type queuedCleanupTask struct {
	taskID      string
	knowledgeID string
}

// sweepRecordingInspector models a queue holding one task per knowledge, so a
// cleanup run can be checked for what it deleted and what it left alone.
type sweepRecordingInspector struct {
	queue   []queuedCleanupTask
	swept   [][]string
	deleted int
	err     error
}

func (i *sweepRecordingInspector) CancelTasksForKnowledge(
	_ context.Context, knowledgeID string,
) (int, int, error) {
	return i.cancelSet(map[string]struct{}{knowledgeID: {}})
}

func (i *sweepRecordingInspector) CancelTasksForKnowledgeIDs(
	_ context.Context, knowledgeIDs map[string]struct{},
) (int, int, error) {
	return i.cancelSet(knowledgeIDs)
}

func (i *sweepRecordingInspector) cancelSet(knowledgeIDs map[string]struct{}) (int, int, error) {
	if i.err != nil {
		return 0, 0, i.err
	}
	swept := make([]string, 0, len(knowledgeIDs))
	for knowledgeID := range knowledgeIDs {
		swept = append(swept, knowledgeID)
	}
	i.swept = append(i.swept, swept)

	kept := make([]queuedCleanupTask, 0, len(i.queue))
	deleted := 0
	for _, task := range i.queue {
		if _, drop := knowledgeIDs[task.knowledgeID]; drop {
			deleted++
			continue
		}
		kept = append(kept, task)
	}
	i.queue = kept
	i.deleted += deleted
	return deleted, 0, nil
}

func (i *sweepRecordingInspector) CancelActiveTasksForKnowledge(context.Context, string) (int, error) {
	return 0, nil
}

func (i *sweepRecordingInspector) HasQueuedTasksForKnowledge(context.Context, string) (bool, error) {
	return false, nil
}

func (i *sweepRecordingInspector) QueuedKnowledgeIDs(context.Context) (map[string]struct{}, error) {
	out := make(map[string]struct{}, len(i.queue))
	for _, task := range i.queue {
		out[task.knowledgeID] = struct{}{}
	}
	return out, nil
}

func (i *sweepRecordingInspector) HasQueuedDeleteTasksForKnowledge(context.Context, string) (bool, error) {
	return false, nil
}

func (i *sweepRecordingInspector) QueueStats(context.Context) ([]types.QueueStat, bool, error) {
	return nil, false, nil
}

func (i *sweepRecordingInspector) WorkerServerStats(context.Context) ([]types.WorkerServerStat, bool, error) {
	return nil, false, nil
}

// recordedEnqueue is one accepted or rejected enqueue call.
type recordedEnqueue struct {
	taskID string
	queue  string
	unique bool
	err    error
}

// dedupingTaskEnqueuer behaves like asynq for the options the cleanup uses: a
// Unique lock keyed on the task type and payload is held while the record lives,
// and a second enqueue carrying the same key is rejected as a duplicate. The
// cleanup pins no task ID on purpose, so that lock is the only deduplication.
type dedupingTaskEnqueuer struct {
	reserved map[string]struct{}
	calls    []recordedEnqueue
	accepted []recordedEnqueue
}

func (e *dedupingTaskEnqueuer) Enqueue(
	task *asynq.Task, opts ...asynq.Option,
) (*asynq.TaskInfo, error) {
	call := recordedEnqueue{}
	for _, opt := range opts {
		switch opt.Type() {
		case asynq.TaskIDOpt:
			call.taskID, _ = opt.Value().(string)
		case asynq.QueueOpt:
			call.queue, _ = opt.Value().(string)
		case asynq.UniqueOpt:
			call.unique = true
		}
	}
	if e.reserved == nil {
		e.reserved = make(map[string]struct{})
	}
	// asynq derives the Unique lock from the task type plus the payload, so the
	// fake keys on the same pair.
	lockKey := task.Type() + ":" + string(task.Payload())
	if call.unique {
		if _, exists := e.reserved[lockKey]; exists {
			call.err = asynq.ErrDuplicateTask
			e.calls = append(e.calls, call)
			return nil, call.err
		}
		e.reserved[lockKey] = struct{}{}
	}
	e.calls = append(e.calls, call)
	e.accepted = append(e.accepted, call)
	return &asynq.TaskInfo{ID: call.taskID, Queue: call.queue, Type: task.Type()}, nil
}

// payloadRecordingEnqueuer keeps the tasks it accepted and whether each one
// carried the Unique lock, so a test can inspect what was scheduled.
type payloadRecordingEnqueuer struct {
	tasks  []*asynq.Task
	unique []bool
}

func (e *payloadRecordingEnqueuer) Enqueue(
	task *asynq.Task, opts ...asynq.Option,
) (*asynq.TaskInfo, error) {
	unique := false
	for _, opt := range opts {
		if opt.Type() == asynq.UniqueOpt {
			unique = true
		}
	}
	e.tasks = append(e.tasks, task)
	e.unique = append(e.unique, unique)
	return &asynq.TaskInfo{ID: "task", Type: task.Type()}, nil
}

// failingTaskEnqueuer rejects every enqueue, standing in for an unreachable
// queue backend.
type failingTaskEnqueuer struct {
	err error
}

func (e *failingTaskEnqueuer) Enqueue(*asynq.Task, ...asynq.Option) (*asynq.TaskInfo, error) {
	return nil, e.err
}

func seedCancellableKnowledge(t *testing.T, db *gorm.DB, id string, status string) {
	t.Helper()
	seedKnowledge(t, db, &types.Knowledge{
		ID: id, TenantID: 1, KnowledgeBaseID: "kb-1",
		ParseStatus: status, SummaryStatus: types.SummaryStatusPending,
	})
}

func cleanupTask(t *testing.T, payload types.KnowledgeTaskCleanupPayload) *asynq.Task {
	t.Helper()
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	return asynq.NewTask(types.TypeKnowledgeTaskCleanup, body)
}

// The cancel request must not walk the queues: that sweep is what timed out on a
// large backlog. It signals the running workers and hands the queued records to
// the cleanup task.
func TestCancelParseSignalsActiveWithoutQueueSweep(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	seedCancellableKnowledge(t, db, "k-1", types.ParseStatusProcessing)
	inspector := &cancelPathInspector{}
	enqueuer := &dedupingTaskEnqueuer{}
	svc := &knowledgeService{
		repo:          repository.NewKnowledgeRepository(db),
		taskInspector: inspector,
		task:          enqueuer,
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))

	got, err := svc.CancelKnowledgeParse(ctx, "k-1")

	require.NoError(t, err)
	assert.Equal(t, types.ParseStatusCancelled, got.ParseStatus)
	assert.Zero(t, inspector.perKnowledgeSweeps, "cancel must not sweep the per-knowledge queue")
	assert.Zero(t, inspector.setSweeps, "cancel must not sweep the queue in batch")
	assert.Equal(t, 1, inspector.activeSignals)
	assert.Equal(t, []string{"k-1"}, inspector.activeKnowledgeIDs)
	require.Len(t, enqueuer.accepted, 1)
	assert.Empty(t, enqueuer.accepted[0].taskID,
		"the cleanup must not pin a task ID: an archived record would hold it for ninety days")
	assert.Equal(t, types.QueueMaintenance, enqueuer.accepted[0].queue)
	assert.True(t, enqueuer.accepted[0].unique, "cleanup enqueue must ask for the Unique lock")

	var row types.Knowledge
	require.NoError(t, db.Where("id = ?", "k-1").First(&row).Error)
	assert.Equal(t, types.ParseStatusCancelled, row.ParseStatus)
	assert.Zero(t, row.PendingSubtasksCount)
	assert.Equal(t, types.SummaryStatusNone, row.SummaryStatus)
}

// A second cancel of the same knowledge base inside the Unique window must not
// put a second cleanup record in the queue.
func TestCancelParseEnqueuesTaskCleanupOnce(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	seedCancellableKnowledge(t, db, "k-1", types.ParseStatusProcessing)
	inspector := &cancelPathInspector{}
	enqueuer := &dedupingTaskEnqueuer{}
	svc := &knowledgeService{
		repo:          repository.NewKnowledgeRepository(db),
		taskInspector: inspector,
		task:          enqueuer,
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))

	_, err := svc.CancelKnowledgeParse(ctx, "k-1")
	require.NoError(t, err)
	// The user re-parses and cancels again while the first cleanup is queued.
	require.NoError(t, db.Model(&types.Knowledge{}).Where("id = ?", "k-1").
		Update("parse_status", types.ParseStatusProcessing).Error)
	_, err = svc.CancelKnowledgeParse(ctx, "k-1")

	require.NoError(t, err, "a deduplicated enqueue must not fail the cancel")
	require.Len(t, enqueuer.calls, 2)
	require.Len(t, enqueuer.accepted, 1, "the queue must hold exactly one cleanup task")
	assert.ErrorIs(t, enqueuer.calls[1].err, asynq.ErrDuplicateTask,
		"the second cancel must be answered by the Unique lock, not by a pinned task ID")
	assert.Equal(t, 2, inspector.activeSignals)
}

// The cleanup removes the queue records of the cancelled documents only; a live
// parse in the same knowledge base keeps its task.
func TestKnowledgeTaskCleanupSweepsOnlyCancelledDocuments(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	seedCancellableKnowledge(t, db, "k-a", types.ParseStatusCancelled)
	seedCancellableKnowledge(t, db, "k-b", types.ParseStatusProcessing)
	inspector := &sweepRecordingInspector{queue: []queuedCleanupTask{
		{taskID: "task-a", knowledgeID: "k-a"},
		{taskID: "task-b", knowledgeID: "k-b"},
	}}
	svc := &knowledgeService{repo: repository.NewKnowledgeRepository(db), taskInspector: inspector}

	require.NoError(t, svc.ProcessKnowledgeTaskCleanup(context.Background(),
		cleanupTask(t, types.KnowledgeTaskCleanupPayload{TenantID: 1, KnowledgeBaseID: "kb-1"})))

	require.Len(t, inspector.swept, 1)
	assert.Equal(t, []string{"k-a"}, inspector.swept[0])
	assert.Equal(t, 1, inspector.deleted)
	require.Len(t, inspector.queue, 1)
	assert.Equal(t, "task-b", inspector.queue[0].taskID, "a live parse must keep its queued task")

	var live types.Knowledge
	require.NoError(t, db.Where("id = ?", "k-b").First(&live).Error)
	assert.Equal(t, types.ParseStatusProcessing, live.ParseStatus)
}

// Nothing about a cleanup failure may reach business state: the documents stay
// cancelled, whether the queue backend fails or the payload is unusable.
func TestKnowledgeTaskCleanupFailureLeavesKnowledgeCancelled(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	seedCancellableKnowledge(t, db, "k-a", types.ParseStatusCancelled)
	inspector := &sweepRecordingInspector{err: fmt.Errorf("redis unavailable")}
	svc := &knowledgeService{repo: repository.NewKnowledgeRepository(db), taskInspector: inspector}

	err := svc.ProcessKnowledgeTaskCleanup(context.Background(),
		cleanupTask(t, types.KnowledgeTaskCleanupPayload{TenantID: 1, KnowledgeBaseID: "kb-1"}))

	require.NoError(t, err, "the queue sweep is best-effort and must not fail the run")
	var row types.Knowledge
	require.NoError(t, db.Where("id = ?", "k-a").First(&row).Error)
	assert.Equal(t, types.ParseStatusCancelled, row.ParseStatus)

	invalid := svc.ProcessKnowledgeTaskCleanup(context.Background(),
		cleanupTask(t, types.KnowledgeTaskCleanupPayload{KnowledgeBaseID: "kb-1"}))
	assert.ErrorIs(t, invalid, asynq.SkipRetry, "a payload without a tenant can never succeed")
	require.NoError(t, db.Where("id = ?", "k-a").First(&row).Error)
	assert.Equal(t, types.ParseStatusCancelled, row.ParseStatus)
}

// A run that fills its batch stops and hands the rest to a continuation
// carrying the cursor of the last document it handled.
func TestKnowledgeTaskCleanupResumesFromCursor(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	ids := make([]string, 0, knowledgeTaskCleanupBatchSize+1)
	rows := make([]*types.Knowledge, 0, knowledgeTaskCleanupBatchSize+1)
	for i := 0; i <= knowledgeTaskCleanupBatchSize; i++ {
		id := fmt.Sprintf("k-%04d", i)
		ids = append(ids, id)
		rows = append(rows, &types.Knowledge{
			ID: id, TenantID: 1, KnowledgeBaseID: "kb-1", ParseStatus: types.ParseStatusCancelled,
		})
	}
	require.NoError(t, db.CreateInBatches(rows, 200).Error)
	inspector := &sweepRecordingInspector{}
	enqueuer := &dedupingTaskEnqueuer{}
	svc := &knowledgeService{
		repo: repository.NewKnowledgeRepository(db), taskInspector: inspector, task: enqueuer,
	}

	require.NoError(t, svc.ProcessKnowledgeTaskCleanup(context.Background(),
		cleanupTask(t, types.KnowledgeTaskCleanupPayload{TenantID: 1, KnowledgeBaseID: "kb-1"})))

	require.Len(t, inspector.swept, 1)
	assert.Len(t, inspector.swept[0], knowledgeTaskCleanupBatchSize)
	cursor := ids[knowledgeTaskCleanupBatchSize-1]
	require.Len(t, enqueuer.accepted, 1)
	assert.Empty(t, enqueuer.accepted[0].taskID)
	assert.False(t, enqueuer.accepted[0].unique,
		"a continuation must not take the Unique lock its predecessor may still hold")

	require.NoError(t, svc.ProcessKnowledgeTaskCleanup(context.Background(),
		cleanupTask(t, types.KnowledgeTaskCleanupPayload{
			TenantID: 1, KnowledgeBaseID: "kb-1", Cursor: cursor,
		})))

	require.Len(t, inspector.swept, 2)
	assert.Equal(t, []string{ids[knowledgeTaskCleanupBatchSize]}, inspector.swept[1])
	assert.Len(t, enqueuer.calls, 1, "the last page must not schedule another run")
}

// The orphan purge passes explicit IDs because the knowledge rows are already
// gone: a status-based scan cannot find them, and there is no remainder to hand
// over, so the run must not consult the knowledge base at all.
func TestKnowledgeTaskCleanupSweepsExplicitIDsWithoutStatusScan(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	// A cancelled row in the same knowledge base proves the run ignores the
	// scan: only the explicit IDs are swept.
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "k-cancelled", TenantID: 1, KnowledgeBaseID: "kb-1",
		ParseStatus: types.ParseStatusCancelled,
	}).Error)
	inspector := &sweepRecordingInspector{}
	svc := &knowledgeService{
		repo:          repository.NewKnowledgeRepository(db),
		taskInspector: inspector,
	}

	err := svc.ProcessKnowledgeTaskCleanup(context.Background(),
		cleanupTask(t, types.KnowledgeTaskCleanupPayload{
			TenantID: 1, KnowledgeBaseID: "kb-1",
			KnowledgeIDs: []string{"knowledge-gone", "knowledge-also-gone"},
		}))

	require.NoError(t, err, "an explicit sweep has no remainder and must not retry")
	require.Len(t, inspector.swept, 1, "one pass, not one per ID")
	require.ElementsMatch(t, []string{"knowledge-gone", "knowledge-also-gone"}, inspector.swept[0])
	require.NotContains(t, inspector.swept[0], "k-cancelled",
		"the status scan must not run: it would sweep unrelated cancelled documents")
}

// A payload with neither a knowledge base nor IDs cannot identify any work; it
// must be dropped instead of retried, because retrying cannot fix it.
func TestKnowledgeTaskCleanupRejectsPayloadWithNoScope(t *testing.T) {
	svc := &knowledgeService{taskInspector: &sweepRecordingInspector{}}

	err := svc.ProcessKnowledgeTaskCleanup(context.Background(),
		cleanupTask(t, types.KnowledgeTaskCleanupPayload{TenantID: 1}))

	require.ErrorContains(t, err, "invalid knowledge task cleanup scope")
	require.True(t, errors.Is(err, asynq.SkipRetry), "an unscoped payload is unfixable by retrying")
}

// Scheduling the sweep is what keeps the cancel request fast, so the enqueued
// payload must carry every requested ID.
func TestScheduleQueueSweepForKnowledgeCarriesExplicitIDs(t *testing.T) {
	enqueuer := &payloadRecordingEnqueuer{}
	svc := &knowledgeService{task: enqueuer}

	err := svc.ScheduleQueueSweepForKnowledge(context.Background(), 7, "kb-1",
		[]string{"knowledge-a", "knowledge-b"})

	require.NoError(t, err)
	require.Len(t, enqueuer.tasks, 1)
	var payload types.KnowledgeTaskCleanupPayload
	require.NoError(t, json.Unmarshal(enqueuer.tasks[0].Payload(), &payload))
	require.Equal(t, uint64(7), payload.TenantID)
	require.Equal(t, "kb-1", payload.KnowledgeBaseID)
	require.Equal(t, []string{"knowledge-a", "knowledge-b"}, payload.KnowledgeIDs)
	require.Equal(t, types.TypeKnowledgeTaskCleanup, enqueuer.tasks[0].Type())
	require.True(t, enqueuer.unique[0], "identical purges must collapse onto one sweep")
}

// A duplicate answer means the work is already queued: it is the deduplication
// working, not a failure the caller should report.
func TestScheduleQueueSweepForKnowledgeTreatsDuplicateAsSuccess(t *testing.T) {
	svc := &knowledgeService{task: &failingTaskEnqueuer{err: asynq.ErrDuplicateTask}}

	require.NoError(t, svc.ScheduleQueueSweepForKnowledge(
		context.Background(), 7, "kb-1", []string{"knowledge-a"}))
}

// A continuation that cannot be queued must fail the run. Returning success
// would retire it: the rows past the batch cap would never be swept and nothing
// would retry, which is how a large backlog silently keeps its tail forever.
func TestKnowledgeTaskCleanupContinuationEnqueueFailureIsRetried(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	rows := make([]*types.Knowledge, 0, knowledgeTaskCleanupBatchSize+1)
	for i := 0; i <= knowledgeTaskCleanupBatchSize; i++ {
		rows = append(rows, &types.Knowledge{
			ID: fmt.Sprintf("k-%04d", i), TenantID: 1, KnowledgeBaseID: "kb-1",
			ParseStatus: types.ParseStatusCancelled,
		})
	}
	require.NoError(t, db.CreateInBatches(rows, 200).Error)
	svc := &knowledgeService{
		repo:          repository.NewKnowledgeRepository(db),
		taskInspector: &sweepRecordingInspector{},
		task:          &failingTaskEnqueuer{err: errors.New("redis unavailable")},
	}

	err := svc.ProcessKnowledgeTaskCleanup(context.Background(),
		cleanupTask(t, types.KnowledgeTaskCleanupPayload{TenantID: 1, KnowledgeBaseID: "kb-1"}))

	require.ErrorContains(t, err, "redis unavailable",
		"a dropped continuation must surface so asynq retries the run")
}

// racingCancelRepo claims the row for deletion between the caller's read and its
// conditional cancel write, which is the race the CAS exists for.
type racingCancelRepo struct {
	interfaces.KnowledgeRepository
	db *gorm.DB
}

func (r racingCancelRepo) MarkKnowledgeCancelled(
	ctx context.Context, tenantID uint64, id string, values map[string]interface{},
) (bool, error) {
	if err := r.db.Model(&types.Knowledge{}).Where("id = ?", id).
		Update("parse_status", types.ParseStatusDeleting).Error; err != nil {
		return false, err
	}
	return r.KnowledgeRepository.MarkKnowledgeCancelled(ctx, tenantID, id, values)
}

// A delete that claimed the row while the cancel was in flight must win: writing
// 'cancelled' over 'deleting' would hide the row from the delete sweep and leave
// a zombie nothing ever settles.
func TestCancelParseYieldsToDeleteClaim(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	seedCancellableKnowledge(t, db, "k-1", types.ParseStatusProcessing)
	inspector := &cancelPathInspector{}
	dupEnqueuer := &dedupingTaskEnqueuer{}
	svc := &knowledgeService{
		repo:          racingCancelRepo{KnowledgeRepository: repository.NewKnowledgeRepository(db), db: db},
		taskInspector: inspector,
		task:          dupEnqueuer,
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))

	got, err := svc.CancelKnowledgeParse(ctx, "k-1")

	require.Error(t, err)
	assert.Nil(t, got)
	var row types.Knowledge
	require.NoError(t, db.Where("id = ?", "k-1").First(&row).Error)
	assert.Equal(t, types.ParseStatusDeleting, row.ParseStatus, "the delete claim must survive the cancel")
	assert.Empty(t, dupEnqueuer.calls, "a cancel that changed nothing must not schedule a cleanup")
}

// Soft-deleted rows are out of scope: the delete path owns them.
func TestKnowledgeTaskCleanupSkipsSoftDeletedDocuments(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	seedCancellableKnowledge(t, db, "k-a", types.ParseStatusCancelled)
	require.NoError(t, db.Where("id = ?", "k-a").Delete(&types.Knowledge{}).Error)
	inspector := &sweepRecordingInspector{}
	svc := &knowledgeService{repo: repository.NewKnowledgeRepository(db), taskInspector: inspector}

	require.NoError(t, svc.ProcessKnowledgeTaskCleanup(context.Background(),
		cleanupTask(t, types.KnowledgeTaskCleanupPayload{TenantID: 1, KnowledgeBaseID: "kb-1"})))

	assert.Empty(t, inspector.swept)
	assert.Zero(t, inspector.deleted)
}
