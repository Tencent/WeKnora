package router

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

type capturedEnqueue struct {
	task *asynq.Task
	opts []asynq.Option
}

type fakeEnqueuer struct {
	calls  []capturedEnqueue
	err    error
	closed bool
}

func (f *fakeEnqueuer) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	f.calls = append(f.calls, capturedEnqueue{task: task, opts: append([]asynq.Option{}, opts...)})
	if f.err != nil {
		return nil, f.err
	}
	return &asynq.TaskInfo{Type: task.Type()}, nil
}

func (f *fakeEnqueuer) Close() error {
	f.closed = true
	return nil
}

func testExecutionWindowConfig(t *testing.T, spec, tz string, queues ...string) *types.ExecutionWindowConfig {
	t.Helper()
	window, err := types.ParseExecutionWindow(spec, tz)
	if err != nil {
		t.Fatalf("ParseExecutionWindow(%q, %q): %v", spec, tz, err)
	}
	if len(queues) == 0 {
		queues = types.DefaultExecutionWindowQueues
	}
	set := make(map[string]struct{}, len(queues))
	for _, queue := range queues {
		set[queue] = struct{}{}
	}
	return &types.ExecutionWindowConfig{Window: window, Queues: set}
}

type staticExecutionWindowSource struct {
	cfg *types.ExecutionWindowConfig
}

func (s staticExecutionWindowSource) Current(context.Context) *types.ExecutionWindowConfig {
	return s.cfg
}

// mutableWindowSettings mimics SystemSettingService's GetString contract for
// tests that change settings between calls.
type mutableWindowSettings struct {
	values map[string]string
}

func (m mutableWindowSettings) GetString(_ context.Context, key, _ string, def string) string {
	if value, ok := m.values[key]; ok {
		return value
	}
	return def
}

func shanghai(t *testing.T, month time.Month, day, hour, minute int) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}
	return time.Date(2026, month, day, hour, minute, 0, 0, loc)
}

func processAtOption(opts []asynq.Option) (time.Time, bool) {
	var at time.Time
	found := false
	for _, opt := range opts {
		if opt.Type() == asynq.ProcessAtOpt {
			at, _ = opt.Value().(time.Time)
			found = true
		}
	}
	return at, found
}

func timeoutOption(opts []asynq.Option) (time.Duration, bool) {
	for _, opt := range opts {
		if opt.Type() == asynq.TimeoutOpt {
			d, ok := opt.Value().(time.Duration)
			return d, ok
		}
	}
	return 0, false
}

func queueOption(opts []asynq.Option) (string, bool) {
	for _, opt := range opts {
		if opt.Type() == asynq.QueueOpt {
			q, ok := opt.Value().(string)
			return q, ok
		}
	}
	return "", false
}

func TestWindowedEnqueuerDefersDeferredQueueTasksOutsideWindow(t *testing.T) {
	cfg := testExecutionWindowConfig(t, "22:00-04:00", "Asia/Shanghai")
	fake := &fakeEnqueuer{}
	enq := &WindowedEnqueuer{
		inner:  fake,
		source: staticExecutionWindowSource{cfg: cfg},
		now:    func() time.Time { return shanghai(t, 12, 17, 10, 0) },
	}

	task := asynq.NewTask(types.TypeChunkExtract, []byte(`{"chunk_id":"c1"}`))
	if _, err := enq.Enqueue(task, asynq.Queue(types.QueueGraph), asynq.MaxRetry(3)); err != nil {
		t.Fatalf("Enqueue returned error: %v", err)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("expected 1 inner enqueue, got %d", len(fake.calls))
	}
	call := fake.calls[0]
	at, ok := processAtOption(call.opts)
	if !ok {
		t.Fatal("expected a ProcessAt option on the deferred task")
	}
	want := shanghai(t, 12, 17, 22, 0)
	if !at.Equal(want) {
		t.Fatalf("ProcessAt = %s, want %s", at.Format(time.RFC3339), want.Format(time.RFC3339))
	}
	if q, ok := queueOption(call.opts); !ok || q != types.QueueGraph {
		t.Fatalf("original Queue option lost: got %q (ok=%v)", q, ok)
	}
	// The appended ProcessAt must come last so it overrides an earlier
	// ProcessIn/ProcessAt the caller may have passed.
	if call.opts[len(call.opts)-1].Type() != asynq.ProcessAtOpt {
		t.Fatal("ProcessAt must be the last option")
	}
}

func TestWindowedEnqueuerPassesThroughInsideWindow(t *testing.T) {
	cfg := testExecutionWindowConfig(t, "22:00-04:00", "Asia/Shanghai")
	fake := &fakeEnqueuer{}
	enq := &WindowedEnqueuer{
		inner:  fake,
		source: staticExecutionWindowSource{cfg: cfg},
		now:    func() time.Time { return shanghai(t, 12, 17, 23, 0) },
	}

	task := asynq.NewTask(types.TypeChunkExtract, nil)
	if _, err := enq.Enqueue(task); err != nil {
		t.Fatalf("Enqueue returned error: %v", err)
	}
	if _, ok := processAtOption(fake.calls[0].opts); ok {
		t.Fatal("inside the window the task must not be deferred")
	}
}

func TestWindowedEnqueuerOverridesEarlierScheduleOutsideWindow(t *testing.T) {
	cfg := testExecutionWindowConfig(t, "22:00-04:00", "Asia/Shanghai")
	fake := &fakeEnqueuer{}
	now := shanghai(t, 12, 17, 10, 0)
	enq := &WindowedEnqueuer{
		inner:  fake,
		source: staticExecutionWindowSource{cfg: cfg},
		now:    func() time.Time { return now },
	}

	task := asynq.NewTask(types.TypeWikiIngest, nil)
	// A follow-up scheduled "in 10 seconds" during the day must still wait
	// for the window: the window's ProcessAt is appended after the caller's.
	if _, err := enq.Enqueue(task, asynq.ProcessIn(10*time.Second)); err != nil {
		t.Fatalf("Enqueue returned error: %v", err)
	}
	at, ok := processAtOption(fake.calls[0].opts)
	if !ok || !at.Equal(shanghai(t, 12, 17, 22, 0)) {
		t.Fatalf("ProcessAt = %s (ok=%v), want 22:00", at.Format(time.RFC3339), ok)
	}
	if fake.calls[0].opts[len(fake.calls[0].opts)-1].Type() != asynq.ProcessAtOpt {
		t.Fatal("window ProcessAt must be last so it wins over ProcessIn")
	}
}

func TestWindowedEnqueuerLeavesOtherQueuesAlone(t *testing.T) {
	cfg := testExecutionWindowConfig(t, "22:00-04:00", "Asia/Shanghai")
	fake := &fakeEnqueuer{}
	enq := &WindowedEnqueuer{
		inner:  fake,
		source: staticExecutionWindowSource{cfg: cfg},
		now:    func() time.Time { return shanghai(t, 12, 17, 10, 0) },
	}

	for _, taskType := range []string{
		types.TypeDocumentProcess,
		types.TypeKnowledgePostProcess,
		types.TypeMemoryExtract,
		types.TypeDataSourceSync,
	} {
		if _, err := enq.Enqueue(asynq.NewTask(taskType, nil)); err != nil {
			t.Fatalf("Enqueue(%s) returned error: %v", taskType, err)
		}
	}
	for _, call := range fake.calls {
		if _, ok := processAtOption(call.opts); ok {
			t.Fatalf("task %q must not be deferred during the day", call.task.Type())
		}
	}
}

func TestWindowedEnqueuerHonoursCustomQueueList(t *testing.T) {
	cfg := testExecutionWindowConfig(t, "22:00-04:00", "Asia/Shanghai", types.QueueGraph)
	fake := &fakeEnqueuer{}
	enq := &WindowedEnqueuer{
		inner:  fake,
		source: staticExecutionWindowSource{cfg: cfg},
		now:    func() time.Time { return shanghai(t, 12, 17, 10, 0) },
	}

	if _, err := enq.Enqueue(asynq.NewTask(types.TypeChunkExtract, nil)); err != nil {
		t.Fatalf("Enqueue(chunk:extract): %v", err)
	}
	if _, err := enq.Enqueue(asynq.NewTask(types.TypeQuestionGeneration, nil)); err != nil {
		t.Fatalf("Enqueue(question:generation): %v", err)
	}
	if _, ok := processAtOption(fake.calls[0].opts); !ok {
		t.Fatal("graph task must be deferred when graph is the configured queue")
	}
	if _, ok := processAtOption(fake.calls[1].opts); ok {
		t.Fatal("question task must pass through when only graph is configured")
	}
}

func TestWindowedEnqueuerDefersTaskTypeAt(t *testing.T) {
	cfg := testExecutionWindowConfig(t, "22:00-04:00", "Asia/Shanghai")
	enq := &WindowedEnqueuer{inner: &fakeEnqueuer{}, source: staticExecutionWindowSource{cfg: cfg}}
	closed := shanghai(t, 12, 17, 10, 0)
	open := shanghai(t, 12, 17, 23, 0)
	if !enq.DefersTaskTypeAt(context.Background(), types.TypeChunkExtract, closed) {
		t.Fatal("closed window must defer a deferred-queue task")
	}
	if enq.DefersTaskTypeAt(context.Background(), types.TypeDocumentProcess, closed) {
		t.Fatal("closed window must not defer a queue outside the deferred set")
	}
	if enq.DefersTaskTypeAt(context.Background(), types.TypeChunkExtract, open) {
		t.Fatal("open window must not defer")
	}
	var nilEnqueuer *WindowedEnqueuer
	if nilEnqueuer.DefersTaskTypeAt(context.Background(), types.TypeChunkExtract, closed) {
		t.Fatal("a nil enqueuer must not report deferral")
	}
	disabled := &WindowedEnqueuer{
		inner:  &fakeEnqueuer{},
		source: staticExecutionWindowSource{cfg: &types.ExecutionWindowConfig{}},
	}
	if disabled.DefersTaskTypeAt(context.Background(), types.TypeChunkExtract, closed) {
		t.Fatal("a disabled window must not report deferral")
	}
}

func TestWindowedEnqueuerCloseForwardsToInner(t *testing.T) {
	fake := &fakeEnqueuer{}
	enq := &WindowedEnqueuer{inner: fake, source: staticExecutionWindowSource{cfg: &types.ExecutionWindowConfig{}}}
	if err := enq.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}
	if !fake.closed {
		t.Fatal("Close must forward to the wrapped enqueuer")
	}
}

func TestDeferTaskToWindowReDefersOutsideWindow(t *testing.T) {
	cfg := testExecutionWindowConfig(t, "22:00-04:00", "Asia/Shanghai")
	fake := &fakeEnqueuer{}
	now := shanghai(t, 12, 17, 10, 0)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(30*time.Minute))
	defer cancel()

	task := asynq.NewTask(types.TypeChunkExtract, []byte(`{"chunk_id":"c1"}`))
	deferred, err := deferTaskToWindow(ctx, task, cfg, fake, now)
	if err != nil {
		t.Fatalf("deferTaskToWindow returned error: %v", err)
	}
	if !deferred {
		t.Fatal("task outside the window must be re-deferred")
	}
	if len(fake.calls) != 1 {
		t.Fatalf("expected 1 re-enqueue, got %d", len(fake.calls))
	}
	call := fake.calls[0]
	if call.task.Type() != types.TypeChunkExtract {
		t.Fatalf("re-enqueued type = %q", call.task.Type())
	}
	at, ok := processAtOption(call.opts)
	if !ok || !at.Equal(shanghai(t, 12, 17, 22, 0)) {
		t.Fatalf("ProcessAt = %s (ok=%v), want 22:00", at.Format(time.RFC3339), ok)
	}
	if q, ok := queueOption(call.opts); !ok || q != types.QueueGraph {
		t.Fatalf("re-enqueued queue = %q (ok=%v), want graph", q, ok)
	}
	timeout, ok := timeoutOption(call.opts)
	if !ok || timeout < 29*time.Minute || timeout > 31*time.Minute {
		t.Fatalf("timeout = %v (ok=%v), want ~30m carried over from the handler deadline", timeout, ok)
	}
}

func TestDeferTaskToWindowLeavesOpenWindowTasksAlone(t *testing.T) {
	cfg := testExecutionWindowConfig(t, "22:00-04:00", "Asia/Shanghai")
	fake := &fakeEnqueuer{}
	now := shanghai(t, 12, 17, 23, 0)

	task := asynq.NewTask(types.TypeChunkExtract, nil)
	deferred, err := deferTaskToWindow(context.Background(), task, cfg, fake, now)
	if err != nil {
		t.Fatalf("deferTaskToWindow returned error: %v", err)
	}
	if deferred || len(fake.calls) != 0 {
		t.Fatal("a task dequeued inside the window must run normally")
	}
}

func TestDeferTaskToWindowSkipsNonDeferredQueues(t *testing.T) {
	cfg := testExecutionWindowConfig(t, "22:00-04:00", "Asia/Shanghai")
	fake := &fakeEnqueuer{}
	now := shanghai(t, 12, 17, 10, 0)

	deferred, err := deferTaskToWindow(context.Background(),
		asynq.NewTask(types.TypeDocumentProcess, nil), cfg, fake, now)
	if err != nil {
		t.Fatalf("deferTaskToWindow returned error: %v", err)
	}
	if deferred {
		t.Fatal("document:process must never be deferred")
	}
}

func TestExecutionWindowGateMiddleware(t *testing.T) {
	cfg := testExecutionWindowConfig(t, "22:00-04:00", "Asia/Shanghai")
	fake := &fakeEnqueuer{}
	now := shanghai(t, 12, 17, 10, 0)
	ran := 0
	handler := executionWindowGate(staticExecutionWindowSource{cfg: cfg}, fake, func() time.Time { return now })(
		asynq.HandlerFunc(func(context.Context, *asynq.Task) error {
			ran++
			return nil
		}),
	)
	if err := handler.ProcessTask(context.Background(), asynq.NewTask(types.TypeChunkExtract, nil)); err != nil {
		t.Fatalf("ProcessTask returned error: %v", err)
	}
	if ran != 0 {
		t.Fatal("handler must not run for a deferred-queue task outside the window")
	}
	if len(fake.calls) != 1 {
		t.Fatalf("task must be re-enqueued once, got %d", len(fake.calls))
	}

	now = shanghai(t, 12, 17, 23, 0)
	if err := handler.ProcessTask(context.Background(), asynq.NewTask(types.TypeChunkExtract, nil)); err != nil {
		t.Fatalf("ProcessTask returned error: %v", err)
	}
	if ran != 1 {
		t.Fatal("handler must run inside the window")
	}
}

func TestExecutionWindowGateMiddlewarePropagatesEnqueueFailure(t *testing.T) {
	cfg := testExecutionWindowConfig(t, "22:00-04:00", "Asia/Shanghai")
	fake := &fakeEnqueuer{err: errors.New("redis down")}
	now := shanghai(t, 12, 17, 10, 0)
	handler := executionWindowGate(staticExecutionWindowSource{cfg: cfg}, fake, func() time.Time { return now })(
		asynq.HandlerFunc(func(context.Context, *asynq.Task) error {
			t.Fatal("handler must not run when re-deferral failed")
			return nil
		}),
	)
	if err := handler.ProcessTask(context.Background(), asynq.NewTask(types.TypeChunkExtract, nil)); err == nil {
		t.Fatal("expected the re-enqueue error to propagate so asynq can retry")
	}
}

func TestExecutionWindowProviderEnvironmentFallback(t *testing.T) {
	t.Run("disabled when unset", func(t *testing.T) {
		t.Setenv(types.EnvExecutionWindow, "")
		cfg := types.NewExecutionWindowProvider(nil).Current(context.Background())
		if cfg == nil {
			t.Fatal("LoadExecutionWindowConfig must never return nil")
		}
		if cfg.Enabled() {
			t.Fatal("empty spec must leave the window disabled")
		}
	})

	t.Run("defaults to the enrichment queues", func(t *testing.T) {
		t.Setenv(types.EnvExecutionWindow, "22:00-04:00")
		t.Setenv(types.EnvExecutionWindowTZ, "Asia/Shanghai")
		t.Setenv(types.EnvExecutionWindowQueues, "")
		cfg := types.NewExecutionWindowProvider(nil).Current(context.Background())
		if !cfg.Enabled() {
			t.Fatal("valid spec must enable the window")
		}
		for _, queue := range types.DefaultExecutionWindowQueues {
			if _, ok := cfg.Queues[queue]; !ok {
				t.Fatalf("default queue %q missing from config", queue)
			}
		}
		if cfg.DefersTaskType(types.TypeDocumentProcess) {
			t.Fatal("document:process must not be deferred by default")
		}
		if !cfg.DefersTaskType(types.TypeChunkExtract) {
			t.Fatal("chunk:extract must be deferred by default")
		}
	})

	t.Run("custom queue list", func(t *testing.T) {
		t.Setenv(types.EnvExecutionWindow, "22:00-04:00")
		t.Setenv(types.EnvExecutionWindowTZ, "Asia/Shanghai")
		t.Setenv(types.EnvExecutionWindowQueues, " graph , question ")
		cfg := types.NewExecutionWindowProvider(nil).Current(context.Background())
		if !cfg.DefersTaskType(types.TypeChunkExtract) || !cfg.DefersTaskType(types.TypeQuestionGeneration) {
			t.Fatal("both configured queues must be deferred")
		}
		if cfg.DefersTaskType(types.TypeWikiIngest) {
			t.Fatal("wiki must not be deferred when it is not in the configured list")
		}
	})

	t.Run("invalid spec degrades to disabled", func(t *testing.T) {
		t.Setenv(types.EnvExecutionWindow, "not-a-window")
		cfg := types.NewExecutionWindowProvider(nil).Current(context.Background())
		if cfg.Enabled() {
			t.Fatal("malformed spec must leave the feature disabled")
		}
	})
}

func TestWindowedEnqueuerFollowsRuntimeSettingChanges(t *testing.T) {
	settings := mutableWindowSettings{values: map[string]string{}}
	provider := types.NewExecutionWindowProvider(settings)
	fake := &fakeEnqueuer{}
	now := shanghai(t, 12, 17, 10, 0)
	enq := &WindowedEnqueuer{
		inner:  fake,
		source: provider,
		now:    func() time.Time { return now },
	}
	task := asynq.NewTask(types.TypeChunkExtract, nil)

	// No setting yet: the window is disabled and the task passes through.
	if _, err := enq.Enqueue(task); err != nil {
		t.Fatalf("Enqueue while disabled: %v", err)
	}
	if _, ok := processAtOption(fake.calls[len(fake.calls)-1].opts); ok {
		t.Fatal("disabled window must not defer tasks")
	}

	// Saving the schedule from the admin UI enables deferral immediately.
	settings.values[types.ExecutionWindowScheduleSettingKey] = "22:00-04:00"
	settings.values[types.ExecutionWindowTimezoneSettingKey] = "Asia/Shanghai"
	if _, err := enq.Enqueue(task); err != nil {
		t.Fatalf("Enqueue after enabling: %v", err)
	}
	at, ok := processAtOption(fake.calls[len(fake.calls)-1].opts)
	if !ok || !at.Equal(shanghai(t, 12, 17, 22, 0)) {
		t.Fatalf("ProcessAt = %s (ok=%v), want 22:00", at.Format(time.RFC3339), ok)
	}

	// Clearing the schedule disables deferral again without a restart.
	settings.values[types.ExecutionWindowScheduleSettingKey] = ""
	if _, err := enq.Enqueue(task); err != nil {
		t.Fatalf("Enqueue after disabling: %v", err)
	}
	if _, ok := processAtOption(fake.calls[len(fake.calls)-1].opts); ok {
		t.Fatal("cleared schedule must stop deferring tasks immediately")
	}
}

func TestExecutionWindowGateFollowsRuntimeSettingChanges(t *testing.T) {
	settings := mutableWindowSettings{values: map[string]string{
		types.ExecutionWindowScheduleSettingKey: "22:00-04:00",
		types.ExecutionWindowTimezoneSettingKey: "Asia/Shanghai",
	}}
	fake := &fakeEnqueuer{}
	now := shanghai(t, 12, 17, 10, 0)
	ran := 0
	handler := executionWindowGate(
		types.NewExecutionWindowProvider(settings), fake, func() time.Time { return now },
	)(asynq.HandlerFunc(func(context.Context, *asynq.Task) error {
		ran++
		return nil
	}))
	task := asynq.NewTask(types.TypeChunkExtract, nil)

	if err := handler.ProcessTask(context.Background(), task); err != nil {
		t.Fatalf("ProcessTask: %v", err)
	}
	if ran != 0 || len(fake.calls) != 1 {
		t.Fatalf("closed window must defer the task: ran=%d calls=%d", ran, len(fake.calls))
	}

	// A runtime update that makes the current time fall inside the window
	// must be honoured by the gate without rebuilding it.
	settings.values[types.ExecutionWindowScheduleSettingKey] = "06:00-12:00"
	if err := handler.ProcessTask(context.Background(), task); err != nil {
		t.Fatalf("ProcessTask after opening: %v", err)
	}
	if ran != 1 || len(fake.calls) != 1 {
		t.Fatalf("open window must run the task: ran=%d calls=%d", ran, len(fake.calls))
	}
}
