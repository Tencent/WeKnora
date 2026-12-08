package router

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

// ResolveDefaultTaskMaxRetry reads the deployment-level default retry count
// through the system setting service:
// setting asynq.default_max_retry > WEKNORA_TASK_DEFAULT_MAX_RETRY > 25.
//
// It reads per call instead of caching at startup because every key registered
// in the system setting registry is expected to take effect at runtime.
func ResolveDefaultTaskMaxRetry(svc interfaces.SystemSettingService, taskType string) int {
	if svc == nil {
		return types.TaskMaxRetryFallback(taskType)
	}
	ctx := context.Background()
	return types.ResolveTaskMaxRetry(func(key, env string, fallback int) int {
		return int(svc.GetInt(ctx, key, env, int64(fallback)))
	}, taskType)
}

// retryDefaultingEnqueuer supplies the deployment-level default retry count to
// tasks that do not choose one. asynq's 25 is a compile-time constant its
// Config cannot change, so enqueue time is the only place to inject a
// deployment value.
type retryDefaultingEnqueuer struct {
	next interfaces.TaskEnqueuer
	// maxRetry is a function so a changed setting applies to the next enqueue;
	// a startup-time value would require a restart to take effect.
	maxRetry func(taskType string) int
}

// NewRetryDefaultingEnqueuer wraps the Redis-backed client. Business code
// receives this as interfaces.TaskEnqueuer, so every enqueued task in standard
// mode passes the defaulting rule.
func NewRetryDefaultingEnqueuer(
	next *asynq.Client, svc interfaces.SystemSettingService,
) interfaces.TaskEnqueuer {
	return &retryDefaultingEnqueuer{
		next: next,
		// The task type is passed so the pipeline can keep its own lower
		// fallback while everything else uses the deployment default.
		maxRetry: func(taskType string) int { return ResolveDefaultTaskMaxRetry(svc, taskType) },
	}
}

// Enqueue adds the default retry count only when the caller did not set one.
func (e *retryDefaultingEnqueuer) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	if !hasExplicitMaxRetry(task, opts) {
		opts = append(opts, asynq.MaxRetry(e.maxRetry(task.Type())))
	}
	return e.next.Enqueue(task, opts...)
}

// readTaskMaxRetryOptions is the seam the fail-open test needs: a real
// *asynq.Task cannot be made unreadable on demand, and the unreadable path is
// exactly the one that must not inject.
var readTaskMaxRetryOptions = readAsynqTaskOptions

// hasExplicitMaxRetry reports whether the caller already chose a retry count,
// either on asynq.NewTask or on Enqueue.
//
// Fail-open: the options attached to a task live in an asynq field this
// package can only reach by reflection (see readAsynqTaskOptions), so an asynq
// upgrade that renames the field turns the read into a failure. That failure
// returns true — no default is injected. Injecting on an unreadable task would
// silently overwrite explicit MaxRetry values (dozens of call sites pass one)
// with the deployment default, with no error to show for it; the opposite
// mistake only keeps asynq's built-in default in the rare upgrade window.
func hasExplicitMaxRetry(task *asynq.Task, opts []asynq.Option) bool {
	if hasMaxRetryOption(opts) {
		return true
	}
	taskOpts, readable := readTaskMaxRetryOptions(task)
	if !readable {
		return true
	}
	return hasMaxRetryOption(taskOpts)
}

func hasMaxRetryOption(opts []asynq.Option) bool {
	for _, opt := range opts {
		if opt.Type() == asynq.MaxRetryOpt {
			return true
		}
	}
	return false
}
