package datasource

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

// erroringTaskEnqueuer fails every enqueue with a fixed error, standing in for
// a second scheduler instance that lost the deterministic TaskID race.
type erroringTaskEnqueuer struct {
	err error
}

func (e *erroringTaskEnqueuer) Enqueue(*asynq.Task, ...asynq.Option) (*asynq.TaskInfo, error) {
	return nil, e.err
}

func newDedupScheduler(t *testing.T, enqueueErr error) (*Scheduler, *fakeSyncLogRepo) {
	t.Helper()

	repo := newFakeDataSourceRepo()
	if err := repo.Create(context.Background(), &types.DataSource{
		ID:           "ds-dup",
		TenantID:     1,
		Status:       types.DataSourceStatusActive,
		SyncSchedule: "* * * * *",
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	logs := newFakeSyncLogRepo()
	return NewScheduler(repo, logs, &erroringTaskEnqueuer{err: enqueueErr}), logs
}

func onlySyncLog(t *testing.T, logs *fakeSyncLogRepo) *types.SyncLog {
	t.Helper()

	logs.mu.Lock()
	defer logs.mu.Unlock()
	if len(logs.logs) != 1 {
		t.Fatalf("sync logs = %d, want 1", len(logs.logs))
	}
	for _, log := range logs.logs {
		return log
	}
	return nil
}

func TestSchedulerTreatsWrappedTaskIDConflictAsDeduplicated(t *testing.T) {
	scheduler, logs := newDedupScheduler(t, fmt.Errorf("enqueue sync task: %w", asynq.ErrTaskIDConflict))

	scheduler.triggerSync("ds-dup", 1)

	log := onlySyncLog(t, logs)
	if log.Status != types.SyncLogStatusCanceled {
		t.Fatalf("sync log status = %q, want %q (error: %q)",
			log.Status, types.SyncLogStatusCanceled, log.ErrorMessage)
	}
}

func TestSchedulerKeepsBareTaskIDConflictDeduplicated(t *testing.T) {
	scheduler, logs := newDedupScheduler(t, asynq.ErrTaskIDConflict)

	scheduler.triggerSync("ds-dup", 1)

	log := onlySyncLog(t, logs)
	if log.Status != types.SyncLogStatusCanceled {
		t.Fatalf("sync log status = %q, want %q (error: %q)",
			log.Status, types.SyncLogStatusCanceled, log.ErrorMessage)
	}
}

func TestSchedulerStillFailsOnRealEnqueueErrors(t *testing.T) {
	scheduler, logs := newDedupScheduler(t, errors.New("redis unreachable"))

	scheduler.triggerSync("ds-dup", 1)

	log := onlySyncLog(t, logs)
	if log.Status != types.SyncLogStatusFailed {
		t.Fatalf("sync log status = %q, want %q (error: %q)",
			log.Status, types.SyncLogStatusFailed, log.ErrorMessage)
	}
}
