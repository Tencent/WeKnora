package datasource

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
)

// ──────────────────────────────────────────────────────────────────────
// Fake implementations for testing
// ──────────────────────────────────────────────────────────────────────

// fakeDataSourceRepo is an in-memory DataSourceRepository.
type fakeDataSourceRepo struct {
	mu          sync.Mutex
	dataSources map[string]*types.DataSource
}

func newFakeDataSourceRepo() *fakeDataSourceRepo {
	return &fakeDataSourceRepo{dataSources: make(map[string]*types.DataSource)}
}

func (r *fakeDataSourceRepo) Create(_ context.Context, ds *types.DataSource) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dataSources[ds.ID] = ds
	return nil
}

func (r *fakeDataSourceRepo) FindByID(_ context.Context, id string) (*types.DataSource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ds, ok := r.dataSources[id]
	if !ok {
		return nil, ErrDataSourceNotFound
	}
	return ds, nil
}

func (r *fakeDataSourceRepo) FindByKnowledgeBase(_ context.Context, kbID string) ([]*types.DataSource, error) {
	return nil, nil
}

func (r *fakeDataSourceRepo) Update(_ context.Context, ds *types.DataSource) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dataSources[ds.ID] = ds
	return nil
}

func (r *fakeDataSourceRepo) UpdateStatus(_ context.Context, id, status string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ds, ok := r.dataSources[id]; ok {
		ds.Status = status
	}
	return nil
}

func (r *fakeDataSourceRepo) UpdateSyncState(ctx context.Context, ds *types.DataSource) error {
	return r.Update(ctx, ds)
}

func (r *fakeDataSourceRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.dataSources, id)
	return nil
}

func (r *fakeDataSourceRepo) FindActive(_ context.Context) ([]*types.DataSource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var result []*types.DataSource
	for _, ds := range r.dataSources {
		if ds.Status == types.DataSourceStatusActive && ds.SyncSchedule != "" {
			result = append(result, ds)
		}
	}
	return result, nil
}

// fakeSyncLogRepo is an in-memory SyncLogRepository.
type fakeSyncLogRepo struct {
	mu   sync.Mutex
	logs map[string]*types.SyncLog
}

func newFakeSyncLogRepo() *fakeSyncLogRepo {
	return &fakeSyncLogRepo{logs: make(map[string]*types.SyncLog)}
}

func (r *fakeSyncLogRepo) Create(_ context.Context, log *types.SyncLog) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if log.ID == "" {
		log.ID = "log-" + time.Now().Format("150405.000")
	}
	r.logs[log.ID] = log
	return nil
}

func (r *fakeSyncLogRepo) FindByID(_ context.Context, id string) (*types.SyncLog, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l, ok := r.logs[id]
	if !ok {
		return nil, ErrSyncLogNotFound
	}
	return l, nil
}

func (r *fakeSyncLogRepo) FindByDataSource(_ context.Context, dsID string, limit, offset int) ([]*types.SyncLog, error) {
	return nil, nil
}

func (r *fakeSyncLogRepo) FindLatest(_ context.Context, dsID string) (*types.SyncLog, error) {
	return nil, nil
}

func (r *fakeSyncLogRepo) Update(_ context.Context, log *types.SyncLog) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.logs[log.ID] = log
	return nil
}

func (r *fakeSyncLogRepo) TouchRunningSync(context.Context, *types.SyncLog) (bool, error) {
	return true, nil
}

func (r *fakeSyncLogRepo) FinishUnqueuedSync(
	ctx context.Context, log *types.SyncLog, _ *types.DataSource,
) error {
	return r.Update(ctx, log)
}

func (r *fakeSyncLogRepo) UpdateResult(ctx context.Context, log *types.SyncLog) error {
	return r.Update(ctx, log)
}

func (r *fakeSyncLogRepo) CancelPendingByDataSource(_ context.Context, dsID string) error {
	return nil
}

func (r *fakeSyncLogRepo) CleanupOldLogs(_ context.Context, retentionDays int) error {
	return nil
}

func (r *fakeSyncLogRepo) HasRunningSync(_ context.Context, dsID string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, log := range r.logs {
		if log.DataSourceID == dsID && log.Status == types.SyncLogStatusRunning {
			return true, nil
		}
	}
	return false, nil
}

// fakeTaskEnqueuer counts how many tasks are enqueued.
type fakeTaskEnqueuer struct {
	count     atomic.Int64
	lastQueue atomic.Value
}

func (e *fakeTaskEnqueuer) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	e.count.Add(1)
	for _, opt := range opts {
		if opt.Type() == asynq.QueueOpt {
			if queue, ok := opt.Value().(string); ok {
				e.lastQueue.Store(queue)
			}
		}
	}
	return &asynq.TaskInfo{ID: "task-fake"}, nil
}

type schedulerEnqueueFunc func(*asynq.Task, ...asynq.Option) (*asynq.TaskInfo, error)

func (f schedulerEnqueueFunc) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	return f(task, opts...)
}

// ──────────────────────────────────────────────────────────────────────
// Tests
// ──────────────────────────────────────────────────────────────────────

func TestScheduler_StartWithActiveDataSources(t *testing.T) {
	repo := newFakeDataSourceRepo()
	_ = repo.Create(context.Background(), &types.DataSource{
		ID:           "ds-1",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "*/2 * * * * *", // every 2 seconds (6-field cron with seconds)
	})
	_ = repo.Create(context.Background(), &types.DataSource{
		ID:           "ds-2",
		TenantID:     1,
		Status:       types.DataSourceStatusPaused, // should NOT be scheduled
		SyncSchedule: "*/2 * * * * *",
	})

	enqueuer := &fakeTaskEnqueuer{}
	scheduler := NewScheduler(repo, newFakeSyncLogRepo(), enqueuer)

	if err := scheduler.Start(context.Background()); err != nil {
		t.Fatalf("Start() error: %v", err)
	}
	defer scheduler.Stop()

	// Only ds-1 should be registered (ds-2 is paused, not returned by FindActive)
	if scheduler.EntryCount() != 1 {
		t.Errorf("EntryCount() = %d, want 1", scheduler.EntryCount())
	}
}

func TestScheduler_CronFires(t *testing.T) {
	repo := newFakeDataSourceRepo()
	_ = repo.Create(context.Background(), &types.DataSource{
		ID:           "ds-fire",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "* * * * * *", // every second
	})

	enqueuer := &fakeTaskEnqueuer{}
	scheduler := NewScheduler(repo, newFakeSyncLogRepo(), enqueuer)

	if err := scheduler.Start(context.Background()); err != nil {
		t.Fatalf("Start() error: %v", err)
	}

	// Wait for at least one tick
	time.Sleep(2500 * time.Millisecond)
	scheduler.Stop()

	if enqueuer.count.Load() == 0 {
		t.Error("expected at least 1 enqueue, got 0")
	}
	if queue, _ := enqueuer.lastQueue.Load().(string); queue != types.QueueSync {
		t.Errorf("scheduled sync queue = %q, want %q", queue, types.QueueSync)
	}
}

func TestScheduler_AddOrUpdate(t *testing.T) {
	enqueuer := &fakeTaskEnqueuer{}
	scheduler := NewScheduler(newFakeDataSourceRepo(), newFakeSyncLogRepo(), enqueuer)
	scheduler.cron.Start()
	defer scheduler.Stop()

	ds := &types.DataSource{
		ID:           "ds-new",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "0 0 * * * *", // every hour
	}

	// Add
	if err := scheduler.AddOrUpdate(ds); err != nil {
		t.Fatalf("AddOrUpdate() error: %v", err)
	}
	if scheduler.EntryCount() != 1 {
		t.Errorf("EntryCount() = %d, want 1", scheduler.EntryCount())
	}

	// Update schedule
	ds.SyncSchedule = "0 30 * * * *" // every half hour
	if err := scheduler.AddOrUpdate(ds); err != nil {
		t.Fatalf("AddOrUpdate() (update) error: %v", err)
	}
	if scheduler.EntryCount() != 1 {
		t.Errorf("after update: EntryCount() = %d, want 1 (should replace, not add)", scheduler.EntryCount())
	}
}

func TestScheduler_AddOrUpdate_PausedIsNoop(t *testing.T) {
	enqueuer := &fakeTaskEnqueuer{}
	scheduler := NewScheduler(newFakeDataSourceRepo(), newFakeSyncLogRepo(), enqueuer)
	scheduler.cron.Start()
	defer scheduler.Stop()

	ds := &types.DataSource{
		ID:           "ds-paused",
		TenantID:     1,
		Status:       types.DataSourceStatusPaused,
		SyncSchedule: "0 0 * * * *",
	}

	if err := scheduler.AddOrUpdate(ds); err != nil {
		t.Fatalf("AddOrUpdate() error: %v", err)
	}
	if scheduler.EntryCount() != 0 {
		t.Errorf("paused ds should not be scheduled, EntryCount() = %d", scheduler.EntryCount())
	}
}

func TestScheduler_AddOrUpdate_EmptyScheduleIsNoop(t *testing.T) {
	enqueuer := &fakeTaskEnqueuer{}
	scheduler := NewScheduler(newFakeDataSourceRepo(), newFakeSyncLogRepo(), enqueuer)
	scheduler.cron.Start()
	defer scheduler.Stop()

	ds := &types.DataSource{
		ID:           "ds-no-sched",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "",
	}

	if err := scheduler.AddOrUpdate(ds); err != nil {
		t.Fatalf("AddOrUpdate() error: %v", err)
	}
	if scheduler.EntryCount() != 0 {
		t.Errorf("empty schedule should not be registered, EntryCount() = %d", scheduler.EntryCount())
	}
}

func TestScheduler_Remove(t *testing.T) {
	enqueuer := &fakeTaskEnqueuer{}
	scheduler := NewScheduler(newFakeDataSourceRepo(), newFakeSyncLogRepo(), enqueuer)
	scheduler.cron.Start()
	defer scheduler.Stop()

	ds := &types.DataSource{
		ID:           "ds-rm",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "0 0 * * * *",
	}

	_ = scheduler.AddOrUpdate(ds)
	if scheduler.EntryCount() != 1 {
		t.Fatalf("pre-remove: EntryCount() = %d, want 1", scheduler.EntryCount())
	}

	scheduler.Remove("ds-rm")
	if scheduler.EntryCount() != 0 {
		t.Errorf("post-remove: EntryCount() = %d, want 0", scheduler.EntryCount())
	}

	// Remove non-existent is safe
	scheduler.Remove("does-not-exist")
}

func TestScheduler_InvalidCron(t *testing.T) {
	enqueuer := &fakeTaskEnqueuer{}
	scheduler := NewScheduler(newFakeDataSourceRepo(), newFakeSyncLogRepo(), enqueuer)
	scheduler.cron.Start()
	defer scheduler.Stop()

	ds := &types.DataSource{
		ID:           "ds-bad",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "not a cron",
	}

	err := scheduler.AddOrUpdate(ds)
	if err == nil {
		t.Fatal("expected error for invalid cron expression")
	}
	if scheduler.EntryCount() != 0 {
		t.Errorf("invalid cron should not be registered, EntryCount() = %d", scheduler.EntryCount())
	}
}

func TestScheduler_InvalidReplacementPreservesSchedule(t *testing.T) {
	repo := newFakeDataSourceRepo()
	enqueuer := &fakeTaskEnqueuer{}
	s := NewScheduler(repo, newFakeSyncLogRepo(), enqueuer)
	ds := &types.DataSource{ID: "replace", Status: types.DataSourceStatusActive, SyncSchedule: "* * * * * *"}
	if err := repo.Create(context.Background(), ds); err != nil {
		t.Fatal(err)
	}
	if err := s.AddOrUpdate(ds); err != nil {
		t.Fatal(err)
	}
	invalid := *ds
	invalid.SyncSchedule = "not-a-cron"
	if err := s.AddOrUpdate(&invalid); err == nil {
		t.Fatal("expected invalid schedule to be rejected")
	}
	if got := s.EntryCount(); got != 1 {
		t.Fatalf("invalid replacement removed existing schedule: entries=%d", got)
	}
	s.cron.Start()
	defer s.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for enqueuer.count.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if enqueuer.count.Load() == 0 {
		t.Fatal("preserved schedule did not enqueue a task")
	}
}

func TestValidateSyncSchedule(t *testing.T) {
	for _, schedule := range []string{"", "0 0 */6 * * *", "@hourly", "@every 6h", "CRON_TZ=UTC 0 0 * * * *"} {
		t.Run(schedule, func(t *testing.T) {
			if err := ValidateSyncSchedule(schedule); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, schedule := range []string{"not-a-cron", "0 0 * * *", "60 * * * * *", "CRON_TZ=Invalid/Zone 0 0 * * * *"} {
		t.Run(schedule, func(t *testing.T) {
			if err := ValidateSyncSchedule(schedule); err == nil {
				t.Fatal("expected invalid schedule to be rejected")
			}
		})
	}
}

func TestScheduler_ConcurrentReplacements(t *testing.T) {
	s := NewScheduler(nil, nil, nil)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			schedule := "0 0 * * * *"
			if i%2 == 0 {
				schedule = "invalid"
			}
			ds := &types.DataSource{ID: "concurrent", Status: types.DataSourceStatusActive, SyncSchedule: schedule}
			if err := s.AddOrUpdate(ds); (err != nil) != (i%2 == 0) {
				t.Errorf("unexpected result for schedule %q: %v", schedule, err)
			}
		}()
	}
	wg.Wait()
	if got := s.EntryCount(); got != 1 {
		t.Fatalf("concurrent replacements left %d entries, want 1", got)
	}
}

func TestScheduler_PauseRemovesEntryWithInvalidStoredSchedule(t *testing.T) {
	s := NewScheduler(nil, nil, nil)
	ds := &types.DataSource{ID: "pause", Status: types.DataSourceStatusActive, SyncSchedule: "0 0 * * * *"}
	if err := s.AddOrUpdate(ds); err != nil {
		t.Fatal(err)
	}
	ds.Status = types.DataSourceStatusPaused
	ds.SyncSchedule = "invalid"
	if err := s.AddOrUpdate(ds); err != nil {
		t.Fatal(err)
	}
	if got := s.EntryCount(); got != 0 {
		t.Fatalf("pause left %d entries", got)
	}
}

func TestScheduler_TriggerSync_InactiveSkipped(t *testing.T) {
	repo := newFakeDataSourceRepo()
	// Create a data source that is paused
	_ = repo.Create(context.Background(), &types.DataSource{
		ID:       "ds-inactive",
		TenantID: 1,
		Status:   types.DataSourceStatusPaused,
	})

	enqueuer := &fakeTaskEnqueuer{}
	scheduler := NewScheduler(repo, newFakeSyncLogRepo(), enqueuer)

	// Directly call triggerSync — it should skip because ds is not active
	scheduler.triggerSync("ds-inactive", 1)

	if enqueuer.count.Load() != 0 {
		t.Error("should not enqueue for inactive data source")
	}
}

func TestScheduler_TriggerSync_NotFound(t *testing.T) {
	repo := newFakeDataSourceRepo()
	enqueuer := &fakeTaskEnqueuer{}
	scheduler := NewScheduler(repo, newFakeSyncLogRepo(), enqueuer)

	// Should not panic, just skip
	scheduler.triggerSync("nonexistent", 1)

	if enqueuer.count.Load() != 0 {
		t.Error("should not enqueue for non-existent data source")
	}
}

func TestScheduler_TriggerSync_ManualSourceSkipped(t *testing.T) {
	repo := newFakeDataSourceRepo()
	ds := &types.DataSource{ID: "ds-manual", TenantID: 1, Status: types.DataSourceStatusActive}
	if err := repo.Create(context.Background(), ds); err != nil {
		t.Fatal(err)
	}
	logs, enqueuer := newFakeSyncLogRepo(), &fakeTaskEnqueuer{}
	NewScheduler(repo, logs, enqueuer).triggerSync(ds.ID, ds.TenantID)
	if enqueuer.count.Load() != 0 || len(logs.logs) != 0 {
		t.Fatal("a data source with no schedule must not enqueue a task or create a log")
	}
}

func TestScheduler_TriggerSync_DuplicateTaskIsCanceled(t *testing.T) {
	repo := newFakeDataSourceRepo()
	ds := &types.DataSource{
		ID:           "ds-duplicate",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "*/15 * * * *",
	}
	if err := repo.Create(context.Background(), ds); err != nil {
		t.Fatal(err)
	}
	redis := asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()}
	firstClient, secondClient := asynq.NewClient(redis), asynq.NewClient(redis)
	t.Cleanup(func() { _ = firstClient.Close() })
	t.Cleanup(func() { _ = secondClient.Close() })

	// Both replicas passed the running-log check before either log was visible.
	firstLogs, secondLogs := newFakeSyncLogRepo(), newFakeSyncLogRepo()
	NewScheduler(repo, firstLogs, firstClient).triggerSync(ds.ID, ds.TenantID)
	firstLog := onlySchedulerSyncLog(t, firstLogs)
	if firstLog.Status != types.SyncLogStatusRunning || firstLog.FinishedAt != nil {
		t.Fatalf("winning sync log = %+v, want running", firstLog)
	}

	inspector := asynq.NewInspector(redis)
	t.Cleanup(func() { _ = inspector.Close() })
	pending, err := inspector.ListPendingTasks(types.QueueSync)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending tasks after first trigger = %d, error = %v, want 1 task", len(pending), err)
	}
	// Reuse the winning task ID to model the same cron minute at a wall-clock boundary.
	secondEnqueue := schedulerEnqueueFunc(func(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
		return secondClient.Enqueue(task, append(opts, asynq.TaskID(pending[0].ID))...)
	})
	NewScheduler(repo, secondLogs, secondEnqueue).triggerSync(ds.ID, ds.TenantID)
	secondLog := onlySchedulerSyncLog(t, secondLogs)
	if secondLog.Status != types.SyncLogStatusCanceled || secondLog.FinishedAt == nil {
		t.Fatalf("duplicate sync log = %+v, want finished and canceled", secondLog)
	}
	pending, err = inspector.ListPendingTasks(types.QueueSync)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending tasks after duplicate trigger = %d, error = %v, want 1 task", len(pending), err)
	}
}

func TestScheduler_TriggerSync_EnqueueFailureIsFailed(t *testing.T) {
	repo := newFakeDataSourceRepo()
	ds := &types.DataSource{
		ID:           "ds-enqueue-failure",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "*/15 * * * *",
	}
	if err := repo.Create(context.Background(), ds); err != nil {
		t.Fatal(err)
	}
	logs := newFakeSyncLogRepo()
	enqueuer := schedulerEnqueueFunc(func(*asynq.Task, ...asynq.Option) (*asynq.TaskInfo, error) {
		return nil, context.DeadlineExceeded
	})
	NewScheduler(repo, logs, enqueuer).triggerSync(ds.ID, ds.TenantID)
	log := onlySchedulerSyncLog(t, logs)
	if log.Status != types.SyncLogStatusFailed ||
		log.FinishedAt == nil ||
		log.ErrorMessage != "enqueue failed: context deadline exceeded" {
		t.Fatalf("sync log = %+v, want finished and failed with enqueue error", log)
	}
}

func onlySchedulerSyncLog(t *testing.T, repo *fakeSyncLogRepo) *types.SyncLog {
	t.Helper()
	if len(repo.logs) != 1 {
		t.Fatalf("got %d sync logs, want 1", len(repo.logs))
	}
	for _, log := range repo.logs {
		return log
	}
	return nil
}

func (*fakeDataSourceRepo) PatchSyncSettings(context.Context, *types.DataSource, types.JSON, []string) error {
	panic("unexpected PatchSyncSettings call")
}
