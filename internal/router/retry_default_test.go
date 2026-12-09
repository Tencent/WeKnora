package router

import (
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// recordingEnqueuer stands in for *asynq.Client so tests can see exactly which
// options the decorator handed downstream.
type recordingEnqueuer struct {
	mu       sync.Mutex
	calls    int
	lastOpts []asynq.Option
}

func (r *recordingEnqueuer) Enqueue(_ *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	r.lastOpts = append([]asynq.Option{}, opts...)
	return &asynq.TaskInfo{ID: "stub"}, nil
}

func (r *recordingEnqueuer) recorded() []asynq.Option {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastOpts
}

func newTestDefaultingEnqueuer(maxRetry func(taskType string) int) (*retryDefaultingEnqueuer, *recordingEnqueuer) {
	next := &recordingEnqueuer{}
	return &retryDefaultingEnqueuer{next: next, maxRetry: maxRetry}, next
}

// maxRetryOption returns the retry count carried by opts, or -1 when the
// decorator injected nothing.
func maxRetryOption(opts []asynq.Option) int {
	for _, opt := range opts {
		if opt.Type() == asynq.MaxRetryOpt {
			if n, ok := opt.Value().(int); ok {
				return n
			}
		}
	}
	return -1
}

func TestRetryDefaultingEnqueuerInjectsDefault(t *testing.T) {
	enqueuer, next := newTestDefaultingEnqueuer(func(string) int { return 7 })

	task := asynq.NewTask("test:inject", nil)
	_, err := enqueuer.Enqueue(task)
	require.NoError(t, err)

	require.Equal(t, 1, next.calls)
	require.Equal(t, 7, maxRetryOption(next.recorded()))
	// The value the consumer will actually act on must match too.
	require.Equal(t, 7, resolveSyncTaskOptions(task, next.recorded(), types.DefaultTaskMaxRetry).maxRetry)
}

func TestRetryDefaultingEnqueuerInjectsZero(t *testing.T) {
	enqueuer, next := newTestDefaultingEnqueuer(func(string) int { return 0 })

	task := asynq.NewTask("test:inject-zero", nil)
	_, err := enqueuer.Enqueue(task)
	require.NoError(t, err)

	// 0 is a real value here, not "unset": it has to reach asynq as MaxRetry(0),
	// which archives the task on its first failure.
	require.Equal(t, 0, maxRetryOption(next.recorded()))
}

func TestRetryDefaultingEnqueuerKeepsExplicitMaxRetry(t *testing.T) {
	tests := []struct {
		name string
		task *asynq.Task
		opts []asynq.Option
		want int
	}{
		{
			name: "explicit on NewTask",
			task: asynq.NewTask("test:explicit-task", nil, asynq.MaxRetry(3)),
			want: 3,
		},
		{
			name: "explicit on Enqueue",
			task: asynq.NewTask("test:explicit-enqueue", nil),
			opts: []asynq.Option{asynq.MaxRetry(3)},
			want: 3,
		},
		{
			name: "explicit in both places",
			task: asynq.NewTask("test:explicit-both", nil, asynq.MaxRetry(3)),
			opts: []asynq.Option{asynq.MaxRetry(4)},
			want: 4,
		},
		{
			name: "explicit zero is not overridden",
			task: asynq.NewTask("test:explicit-zero", nil, asynq.MaxRetry(0)),
			want: 0,
		},
		{
			name: "explicit zero on Enqueue is not overridden",
			task: asynq.NewTask("test:explicit-zero-enqueue", nil),
			opts: []asynq.Option{asynq.MaxRetry(0)},
			want: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enqueuer, next := newTestDefaultingEnqueuer(func(string) int { return 25 })

			_, err := enqueuer.Enqueue(tt.task, tt.opts...)
			require.NoError(t, err)

			recorded := next.recorded()
			// Enqueue-level options win over the ones attached to the task, as
			// asynq.Client does, so the effective value is what matters.
			require.Equal(t, tt.want, resolveSyncTaskOptions(tt.task, recorded, types.DefaultTaskMaxRetry).maxRetry)
			if len(tt.opts) == 0 {
				// Nothing was appended: the task's own option is the only source.
				require.Equal(t, -1, maxRetryOption(recorded))
			}
		})
	}
}

func TestRetryDefaultingEnqueuerKeepsOtherOptions(t *testing.T) {
	enqueuer, next := newTestDefaultingEnqueuer(func(string) int { return 5 })

	_, err := enqueuer.Enqueue(asynq.NewTask("test:queue", nil), asynq.Queue(types.QueueSummary))
	require.NoError(t, err)

	recorded := next.recorded()
	require.Len(t, recorded, 2)
	require.Equal(t, asynq.QueueOpt, recorded[0].Type())
	require.Equal(t, 5, maxRetryOption(recorded))
}

func TestRetryDefaultingEnqueuerFailsOpenWhenOptionsUnreadable(t *testing.T) {
	original := readTaskMaxRetryOptions
	t.Cleanup(func() { readTaskMaxRetryOptions = original })
	// The value asynq upgrade hazard: the option field cannot be read, so the
	// decorator must assume the caller set its own retry count.
	readTaskMaxRetryOptions = func(*asynq.Task) ([]asynq.Option, bool) { return nil, false }

	enqueuer, next := newTestDefaultingEnqueuer(func(string) int { return 25 })
	_, err := enqueuer.Enqueue(asynq.NewTask("test:unreadable", nil, asynq.MaxRetry(3)))
	require.NoError(t, err)

	require.Empty(t, next.recorded(), "no option may be injected when the task options are unreadable")
}

func TestRetryDefaultingEnqueuerTreatsNilTaskAsUnreadable(t *testing.T) {
	enqueuer, next := newTestDefaultingEnqueuer(func(string) int { return 25 })
	_, err := enqueuer.Enqueue(nil)
	require.NoError(t, err)
	require.Empty(t, next.recorded())
}

func TestRetryDefaultingEnqueuerRereadsValuePerEnqueue(t *testing.T) {
	values := []int{5, 6}
	calls := 0
	enqueuer, next := newTestDefaultingEnqueuer(func(string) int {
		value := values[calls]
		calls++
		return value
	})

	_, err := enqueuer.Enqueue(asynq.NewTask("test:first", nil))
	require.NoError(t, err)
	require.Equal(t, 5, maxRetryOption(next.recorded()))

	_, err = enqueuer.Enqueue(asynq.NewTask("test:second", nil))
	require.NoError(t, err)
	// A setting edited at runtime applies to the next enqueue, no restart.
	require.Equal(t, 6, maxRetryOption(next.recorded()))
}

func TestResolveDefaultTaskMaxRetryWithoutService(t *testing.T) {
	require.Equal(t, types.DefaultTaskMaxRetry, ResolveDefaultTaskMaxRetry(nil, "test:any"))
}

// The pipeline keeps its own lower fallback: a failed parse is not a cheap
// message delivery, so defaulting it to 25 retries would multiply the work a
// systemic outage causes.
func TestResolveDefaultTaskMaxRetryUsesPipelineFallback(t *testing.T) {
	pipelineTypes := []string{
		types.TypeDocumentProcess,
		types.TypeKnowledgePostProcess,
		types.TypeChunkExtract,
	}
	for _, taskType := range pipelineTypes {
		require.Equal(t, types.PipelineTaskMaxRetry, ResolveDefaultTaskMaxRetry(nil, taskType),
			"task type %s must fall back to the pipeline count", taskType)
	}
	require.Equal(t, types.DefaultTaskMaxRetry, ResolveDefaultTaskMaxRetry(nil, types.TypeKnowledgeAutoTag))
}

// The enqueuer passes each task's own type to the resolver, so a single
// decorator can apply different fallbacks per task.
func TestRetryDefaultingEnqueuerResolvesPerTaskType(t *testing.T) {
	seen := make([]string, 0, 2)
	enqueuer, next := newTestDefaultingEnqueuer(func(taskType string) int {
		seen = append(seen, taskType)
		return types.TaskMaxRetryFallback(taskType)
	})

	_, err := enqueuer.Enqueue(asynq.NewTask(types.TypeDocumentProcess, nil))
	require.NoError(t, err)
	require.Equal(t, types.PipelineTaskMaxRetry, maxRetryOption(next.recorded()))

	_, err = enqueuer.Enqueue(asynq.NewTask(types.TypeKnowledgeAutoTag, nil))
	require.NoError(t, err)
	require.Equal(t, types.DefaultTaskMaxRetry, maxRetryOption(next.recorded()))

	require.Equal(t, []string{types.TypeDocumentProcess, types.TypeKnowledgeAutoTag}, seen)
}
