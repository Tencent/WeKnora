package router

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type stubTaskKnowledge struct{ interfaces.KnowledgeService }

func (stubTaskKnowledge) GetRepository() interfaces.KnowledgeRepository { return nil }

type (
	stubTaskKB struct {
		interfaces.KnowledgeBaseService
	}
	stubTaskTag     struct{ interfaces.KnowledgeTagService }
	stubTaskDS      struct{ interfaces.DataSourceService }
	stubTaskHandler struct{ interfaces.TaskHandler }
	stubTaskTempDoc struct {
		interfaces.TemporaryDocumentService
	}
)

type stubTaskMemory struct {
	interfaces.MemoryService
	onHandle func(context.Context, *asynq.Task) error
}

func (s *stubTaskMemory) Handle(ctx context.Context, t *asynq.Task) error {
	if s.onHandle != nil {
		return s.onHandle(ctx, t)
	}
	return nil
}

type routerTestCleaner struct {
	mu    sync.Mutex
	names []string
	hooks []types.CleanupFunc
}

func (c *routerTestCleaner) Register(fn types.CleanupFunc) { c.RegisterWithName("", fn) }
func (c *routerTestCleaner) RegisterWithName(name string, fn types.CleanupFunc) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.names = append(c.names, name)
	c.hooks = append(c.hooks, fn)
}
func (c *routerTestCleaner) Promote(_ string) {}
func (c *routerTestCleaner) Cleanup(_ context.Context) []error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var errs []error
	for i := len(c.hooks) - 1; i >= 0; i-- {
		if err := c.hooks[i](); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func TestRunAsynqServerStartsNonBlockingProcessesTasksAndShutsDownViaCleaner(t *testing.T) {
	mini := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mini.Addr()}

	handled := make(chan string, 1)
	memHandler := &stubTaskMemory{
		onHandle: func(_ context.Context, task *asynq.Task) error {
			handled <- string(task.Payload())
			return nil
		},
	}

	coreSrv := asynq.NewServer(opt, asynq.Config{
		Concurrency:     2,
		Queues:          map[string]int{types.QueueDefault: 1},
		ShutdownTimeout: 2 * time.Second,
	})
	wikiSrv := asynq.NewServer(opt, asynq.Config{
		Concurrency:     1,
		Queues:          map[string]int{types.QueueWiki: 1},
		ShutdownTimeout: 2 * time.Second,
	})

	cleaner := &routerTestCleaner{}
	ctrl := NewAsynqController()
	params := AsynqTaskParams{
		CoreServer:           coreSrv,
		WikiServer:           wikiSrv,
		KnowledgeService:     stubTaskKnowledge{},
		KnowledgeBaseService: stubTaskKB{},
		TagService:           stubTaskTag{},
		DataSourceService:    stubTaskDS{},
		ChunkExtractor:       stubTaskHandler{},
		DataTableSummary:     stubTaskHandler{},
		ImageMultimodal:      stubTaskHandler{},
		KnowledgePostProcess: stubTaskHandler{},
		KnowledgeAutoTag:     stubTaskHandler{},
		KnowledgeBaseProfile: stubTaskHandler{},
		QualityEvaluate:      stubTaskHandler{},
		WikiIngest:           stubTaskHandler{},
		TemporaryDocument:    stubTaskTempDoc{},
		MemoryService:        memHandler,
		ResourceCleaner:      cleaner,
		Controller:           ctrl,
	}

	mux, err := RunAsynqServer(params)
	if err != nil {
		t.Fatalf("RunAsynqServer() error: %v", err)
	}
	if mux == nil {
		t.Fatal("RunAsynqServer() returned nil mux")
	}

	client := asynq.NewClient(opt)
	t.Cleanup(func() { _ = client.Close() })

	_, err = client.Enqueue(
		asynq.NewTask(types.TypeMemoryExtract, []byte(`{"ping":"ok"}`)),
		asynq.Queue(types.QueueDefault),
	)
	if err != nil {
		t.Fatalf("enqueue test task: %v", err)
	}

	select {
	case payload := <-handled:
		if payload != `{"ping":"ok"}` {
			t.Fatalf("unexpected payload = %q", payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for asynq server to process enqueued task")
	}

	// Stopping dequeue early (as cmd/server does on first SIGTERM) must be safe
	// and idempotent before ResourceCleaner runs Shutdown.
	ctrl.Stop()
	ctrl.Stop()

	// Cleaner must have registered AsynqServers and shut down all started pools cleanly.
	if len(cleaner.names) != 1 || cleaner.names[0] != "AsynqServers" {
		t.Fatalf("cleaner registrations = %v, want [AsynqServers]", cleaner.names)
	}
	if errs := cleaner.Cleanup(context.Background()); len(errs) != 0 {
		t.Fatalf("Cleanup() errors: %v", errs)
	}

	// Starting an already-closed server must return asynq.ErrServerClosed and
	// roll back any earlier pools started in the same RunAsynqServer call.
	freshSrv := asynq.NewServer(opt, asynq.Config{
		Concurrency:     1,
		Queues:          map[string]int{types.QueueDefault: 1},
		ShutdownTimeout: time.Second,
	})
	params.CoreServer = freshSrv
	params.WikiServer = wikiSrv // already closed above
	rollbackCleaner := &routerTestCleaner{}
	params.ResourceCleaner = rollbackCleaner
	if _, err := RunAsynqServer(params); err == nil {
		t.Fatal("expected error when starting already-closed asynq server, got nil")
	}
	if len(rollbackCleaner.names) != 0 {
		t.Fatalf("failed RunAsynqServer must not register cleaner hooks, got %v", rollbackCleaner.names)
	}
	// freshSrv must have been shut down during rollback (starting it again fails).
	if err := freshSrv.Start(mux); err == nil {
		freshSrv.Shutdown()
		t.Fatal("expected rollback to shut down already-started pool on later Start failure")
	}
}

func TestShutdownAsynqServersDrainsPoolsInParallel(t *testing.T) {
	mini := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mini.Addr()}

	const poolShutdown = 250 * time.Millisecond
	startedCh := make(chan struct{}, 2)
	releaseCh := make(chan struct{})
	t.Cleanup(func() { close(releaseCh) })

	blockingHandler := &stubTaskMemory{
		onHandle: func(_ context.Context, _ *asynq.Task) error {
			startedCh <- struct{}{}
			<-releaseCh
			return nil
		},
	}

	coreSrv := asynq.NewServer(opt, asynq.Config{
		Concurrency:     1,
		Queues:          map[string]int{types.QueueDefault: 1},
		ShutdownTimeout: poolShutdown,
	})
	wikiSrv := asynq.NewServer(opt, asynq.Config{
		Concurrency:     1,
		Queues:          map[string]int{types.QueueWiki: 1},
		ShutdownTimeout: poolShutdown,
	})

	cleaner := &routerTestCleaner{}
	_, err := RunAsynqServer(AsynqTaskParams{
		CoreServer:           coreSrv,
		WikiServer:           wikiSrv,
		KnowledgeService:     stubTaskKnowledge{},
		KnowledgeBaseService: stubTaskKB{},
		TagService:           stubTaskTag{},
		DataSourceService:    stubTaskDS{},
		ChunkExtractor:       stubTaskHandler{},
		DataTableSummary:     stubTaskHandler{},
		ImageMultimodal:      stubTaskHandler{},
		KnowledgePostProcess: stubTaskHandler{},
		KnowledgeAutoTag:     stubTaskHandler{},
		KnowledgeBaseProfile: stubTaskHandler{},
		QualityEvaluate:      stubTaskHandler{},
		WikiIngest:           stubTaskHandler{},
		TemporaryDocument:    stubTaskTempDoc{},
		MemoryService:        blockingHandler,
		ResourceCleaner:      cleaner,
	})
	if err != nil {
		t.Fatalf("RunAsynqServer() error: %v", err)
	}

	client := asynq.NewClient(opt)
	t.Cleanup(func() { _ = client.Close() })
	for _, q := range []string{types.QueueDefault, types.QueueWiki} {
		if _, err := client.Enqueue(
			asynq.NewTask(types.TypeMemoryExtract, []byte(`{}`)),
			asynq.Queue(q),
		); err != nil {
			t.Fatalf("enqueue into %s: %v", q, err)
		}
	}

	// Wait until both pools have an active in-flight task.
	for i := 0; i < 2; i++ {
		select {
		case <-startedCh:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for in-flight task %d", i+1)
		}
	}

	// Parallel shutdown across 2 pools must take ~1x poolShutdown (not >=2x).
	start := time.Now()
	if errs := cleaner.Cleanup(context.Background()); len(errs) != 0 {
		t.Fatalf("Cleanup() errors: %v", errs)
	}
	elapsed := time.Since(start)
	if elapsed >= 2*poolShutdown {
		t.Fatalf("parallel shutdown took %v (>= 2x %v), expected concurrent pool drain", elapsed, poolShutdown)
	}
}

func TestSyncTaskExecutorStopWithinDrainsActiveCancelsDelayedAndRejectsNew(t *testing.T) {
	exec := NewSyncTaskExecutor()

	activeStarted := make(chan struct{})
	releaseActive := make(chan struct{})
	activeCompleted := make(chan struct{})
	delayedRan := make(chan struct{}, 1)

	exec.RegisterHandler("active", func(_ context.Context, _ *asynq.Task) error {
		close(activeStarted)
		<-releaseActive
		close(activeCompleted)
		return nil
	})
	exec.RegisterHandler("delayed", func(_ context.Context, _ *asynq.Task) error {
		delayedRan <- struct{}{}
		return nil
	})

	if _, err := exec.Enqueue(asynq.NewTask("active", nil)); err != nil {
		t.Fatalf("enqueue active: %v", err)
	}
	if _, err := exec.Enqueue(asynq.NewTask("delayed", nil), asynq.ProcessIn(10*time.Second)); err != nil {
		t.Fatalf("enqueue delayed: %v", err)
	}

	select {
	case <-activeStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("active task did not start")
	}

	stopDone := make(chan struct{})
	go func() {
		defer close(stopDone)
		exec.StopWithin(3 * time.Second)
	}()

	time.Sleep(40 * time.Millisecond)
	// New tasks must be rejected once shutdown begins.
	if _, err := exec.Enqueue(asynq.NewTask("active", nil)); err == nil {
		t.Fatal("expected Enqueue to fail after StopWithin started")
	}

	close(releaseActive)
	select {
	case <-stopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("StopWithin did not return after active task completed and delayed task was cancelled")
	}

	select {
	case <-activeCompleted:
	default:
		t.Fatal("active task did not finish before StopWithin returned")
	}
	select {
	case <-delayedRan:
		t.Fatal("delayed task should have been aborted on StopWithin")
	default:
	}
}
