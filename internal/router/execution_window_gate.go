package router

import (
	"context"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

// executionWindowGate is the consumer-side half of the execution window.
//
// The enqueuer only decides what happens at enqueue time: a task scheduled
// for the 22:00 opening can still be sitting in `pending` when the window
// closes (the backlog outlasted the window) and asynq would start it in
// daytime anyway. The gate catches exactly that: a deferred-queue task pulled
// while the window is closed is re-enqueued for the next opening and the
// handler is skipped. In-flight tasks are never interrupted — this is the
// "finish-current" semantics: only new starts outside the window are
// prevented.
func executionWindowGate(
	source executionWindowConfigSource,
	enq interfaces.TaskEnqueuer,
	now func() time.Time,
) asynq.MiddlewareFunc {
	return func(next asynq.Handler) asynq.Handler {
		return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
			cfg := &types.ExecutionWindowConfig{}
			if source != nil {
				cfg = source.Current(ctx)
			}
			deferred, err := deferTaskToWindow(ctx, t, cfg, enq, now())
			if err != nil {
				// Let asynq retry normally: the task is still in hand.
				return err
			}
			if deferred {
				// Re-enqueued for the next opening; mark this delivery done.
				return nil
			}
			return next.ProcessTask(ctx, t)
		})
	}
}

// deferTaskToWindow re-defers the task when the window is closed and reports
// whether it did. It returns an error only if the re-enqueue itself failed.
func deferTaskToWindow(
	ctx context.Context,
	t *asynq.Task,
	cfg *types.ExecutionWindowConfig,
	enq interfaces.TaskEnqueuer,
	now time.Time,
) (bool, error) {
	if enq == nil || t == nil || !cfg.Enabled() || !cfg.DefersTaskType(t.Type()) || cfg.Window.IsOpenAt(now) {
		return false, nil
	}
	next := asynq.NewTask(t.Type(), t.Payload())
	if headers := t.Headers(); len(headers) > 0 {
		next = asynq.NewTaskWithHeaders(t.Type(), t.Payload(), headers)
	}
	if _, err := enq.Enqueue(next, deferralOptions(ctx, t, cfg.Window.NextOpen(now))...); err != nil {
		return false, fmt.Errorf("execution window: re-defer %s: %w", t.Type(), err)
	}
	return true, nil
}

// deferralOptions rebuilds the asynq options of a task that is being
// re-deferred. asynq does not expose a dequeued task's original options, so
// everything the handler context carries is used: queue name, remaining
// retry budget, and the deadline (asynq sets it from the task's Timeout when
// execution starts — without carrying it over, a wiki ingest task would fall
// back to asynq's 30 minute default instead of the configured 1h).
func deferralOptions(ctx context.Context, t *asynq.Task, processAt time.Time) []asynq.Option {
	opts := make([]asynq.Option, 0, 5)
	if queue, ok := asynq.GetQueueName(ctx); ok && queue != "" {
		opts = append(opts, asynq.Queue(queue))
	} else if queue, ok := types.QueueForTaskType(t.Type()); ok {
		opts = append(opts, asynq.Queue(queue))
	}
	if maxRetry, ok := asynq.GetMaxRetry(ctx); ok {
		retried := 0
		if n, ok := asynq.GetRetryCount(ctx); ok {
			retried = n
		}
		remaining := maxRetry - retried
		if remaining < 0 {
			remaining = 0
		}
		opts = append(opts, asynq.MaxRetry(remaining))
	}
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining > 0 {
			opts = append(opts, asynq.Timeout(remaining))
		}
	}
	opts = append(opts, asynq.ProcessAt(processAt))
	return opts
}
