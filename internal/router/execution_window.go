package router

import (
	"context"
	"io"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

// executionWindowConfigSource resolves the current execution window settings.
// Production uses *types.ExecutionWindowProvider (backed by system_settings),
// so changes made on the system administration page take effect without a
// restart.
type executionWindowConfigSource interface {
	Current(ctx context.Context) *types.ExecutionWindowConfig
}

// WindowedEnqueuer defers tasks of the configured queues to the next opening
// of the execution window. Everything else — other queues, and any task
// enqueued while the window is already open — passes straight through.
//
// Deferral uses asynq's own scheduled state (ProcessAt): a scheduled task
// does not occupy a worker slot and is moved to pending by asynq's forwarder
// when due. Appending our ProcessAt last also overrides any earlier
// ProcessIn/ProcessAt the caller passed, which is what we want: a follow-up
// scheduled "in 10 seconds" at 14:00 should still wait for the window.
type WindowedEnqueuer struct {
	inner  interfaces.TaskEnqueuer
	source executionWindowConfigSource
	now    func() time.Time
}

// NewWindowedTaskEnqueuer wraps the asynq client with the execution window.
// The wrapper is always installed when Redis/asynq is available: whether the
// window is enabled is decided per enqueue from the live system settings, so
// an administrator can enable or disable it without a restart.
func NewWindowedTaskEnqueuer(
	inner *asynq.Client, provider *types.ExecutionWindowProvider,
) interfaces.TaskEnqueuer {
	if inner == nil {
		return nil
	}
	// Warm the parsed configuration and emit the effective-mode log line at
	// startup. The provider caches by raw settings values, so subsequent
	// changes are picked up automatically.
	if provider != nil {
		provider.Current(context.Background())
	}
	return &WindowedEnqueuer{inner: inner, source: provider, now: time.Now}
}

func (e *WindowedEnqueuer) current(ctx context.Context) *types.ExecutionWindowConfig {
	if e == nil || e.source == nil {
		return &types.ExecutionWindowConfig{}
	}
	return e.source.Current(ctx)
}

func (e *WindowedEnqueuer) currentTime() time.Time {
	if e == nil || e.now == nil {
		return time.Now()
	}
	return e.now()
}

// Enqueue satisfies interfaces.TaskEnqueuer.
func (e *WindowedEnqueuer) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	cfg := e.current(context.Background())
	if task == nil || !cfg.DefersTaskType(task.Type()) {
		return e.inner.Enqueue(task, opts...)
	}
	now := e.currentTime()
	if cfg.Window.IsOpenAt(now) {
		return e.inner.Enqueue(task, opts...)
	}
	deferred := make([]asynq.Option, 0, len(opts)+1)
	deferred = append(deferred, opts...)
	deferred = append(deferred, asynq.ProcessAt(cfg.Window.NextOpen(now)))
	return e.inner.Enqueue(task, deferred...)
}

// DefersTaskTypeAt reports whether a task of taskType enqueued at would be
// parked in the scheduled state for the next window opening. Recovery paths
// use it to avoid re-arming work the window deliberately deferred.
func (e *WindowedEnqueuer) DefersTaskTypeAt(
	ctx context.Context, taskType string, at time.Time,
) bool {
	if e == nil {
		return false
	}
	cfg := e.current(ctx)
	return cfg.DefersTaskType(taskType) && !cfg.Window.IsOpenAt(at)
}

// Close forwards to the wrapped enqueuer so the ResourceCleaner hook still
// releases the Redis connection on shutdown.
func (e *WindowedEnqueuer) Close() error {
	if e == nil {
		return nil
	}
	if closer, ok := e.inner.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}
