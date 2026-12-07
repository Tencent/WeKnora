package router

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// The cancel request path may only stop workers that are running right now. A
// queued record for the same knowledge must survive: deleting it is the sweep
// that timed out, and the cleanup task owns it now.
func TestCancelActiveTasksForKnowledgeSignalsOnlyActiveWork(t *testing.T) {
	server := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: server.Addr()})
	asynqClient := asynq.NewClientFromRedisClient(redisClient)
	t.Cleanup(func() {
		_ = asynqClient.Close()
		_ = redisClient.Close()
	})

	inspector := &asynqTaskInspector{
		inspector: asynq.NewInspectorFromRedisClient(redisClient),
		redis:     redisClient,
	}
	worker := asynq.NewServerFromRedisClient(redisClient, asynq.Config{
		Concurrency:              1,
		Queues:                   map[string]int{types.QueueDefault: 1},
		TaskCheckInterval:        10 * time.Millisecond,
		DelayedTaskCheckInterval: time.Hour,
		RetryDelayFunc: func(_ int, _ error, _ *asynq.Task) time.Duration {
			return time.Hour
		},
		ShutdownTimeout: time.Second,
		LogLevel:        asynq.FatalLevel,
	})

	started := make(chan struct{}, 2)
	returned := make(chan struct{}, 2)
	mux := asynq.NewServeMux()
	mux.HandleFunc(types.TypeDocumentProcess, func(ctx context.Context, _ *asynq.Task) error {
		started <- struct{}{}
		<-ctx.Done()
		returned <- struct{}{}
		return ctx.Err()
	})
	if err := worker.Start(mux); err != nil {
		t.Fatalf("start asynq worker: %v", err)
	}
	t.Cleanup(worker.Shutdown)
	waitForAsynqCancellationSubscriber(t, redisClient)

	const activeTaskID = "active-cancel-target"
	enqueueTask(t, asynqClient, types.TypeDocumentProcess,
		`{"knowledge_base_id":"kb-1","knowledge_id":"knowledge-1"}`, activeTaskID)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("active handler did not start")
	}
	waitForTaskState(t, inspector.inspector, activeTaskID, asynq.TaskStateActive)

	// Same knowledge, but still queued behind the only worker slot.
	const queuedTaskID = "queued-cancel-sibling"
	enqueueTask(t, asynqClient, types.TypeDocumentProcess,
		`{"knowledge_base_id":"kb-1","knowledge_id":"knowledge-1"}`, queuedTaskID)

	cancelled, err := inspector.CancelActiveTasksForKnowledge(context.Background(), "knowledge-1")
	if err != nil {
		t.Fatalf("cancel active tasks: %v", err)
	}
	if cancelled != 1 {
		t.Fatalf("cancelled = %d, want only the running worker", cancelled)
	}
	// The worker is the only one running, so the first handler to return is the
	// one that was signalled.
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled handler did not return")
	}

	// The sibling must still be in the queue: the cheapest half of the cancel
	// deletes nothing, so the asynchronous cleanup task has work to do.
	deadline := time.Now().Add(5 * time.Second)
	for {
		task, err := inspector.inspector.GetTaskInfo(types.QueueDefault, queuedTaskID)
		if err != nil {
			t.Fatalf("queued task for the same knowledge was removed by the active cancel: %v", err)
		}
		switch task.State {
		case asynq.TaskStatePending, asynq.TaskStateActive:
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("queued task %s left the live states as %v", queuedTaskID, task.State)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
