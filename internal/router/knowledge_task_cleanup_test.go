package router

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func cleanupInspector(t *testing.T) (*asynqTaskInspector, *asynq.Client, *redis.Client) {
	t.Helper()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	queue := asynq.NewClientFromRedisClient(client)
	t.Cleanup(func() { _ = client.Close() })
	t.Cleanup(func() { _ = queue.Close() })
	a := &asynqTaskInspector{inspector: asynq.NewInspectorFromRedisClient(client), redis: client}
	return a, queue, client
}

func waitForKnowledgeCleanup(t *testing.T, a *asynqTaskInspector) {
	t.Helper()
	require.Eventually(t, func() bool {
		a.cleanup.mu.Lock()
		defer a.cleanup.mu.Unlock()
		return !a.cleanup.running
	}, 10*time.Second, 10*time.Millisecond)
}

func TestKnowledgeCleanupBatchesDocumentsWithoutCrossingAttemptOrTenant(t *testing.T) {
	a, queue, _ := cleanupInspector(t)
	const old = `{"tenant_id":7,"knowledge_id":"doc","attempt":1}`
	for i := 0; i < 2*listPageSize+5; i++ {
		enqueueTask(t, queue, types.TypeChunkExtract, old, fmt.Sprintf("old-%d", i))
	}
	enqueueTask(t, queue, types.TypeDocumentProcess, `{"tenant_id":7,"knowledge_id":"doc","attempt":2}`, "new")
	enqueueTask(t, queue, types.TypeDocumentProcess, `{"tenant_id":8,"knowledge_id":"doc"}`, "other-tenant")
	enqueueTask(t, queue, types.TypeDocumentProcess, `{"tenant_id":7,"knowledge_id":"other"}`, "other-doc")
	enqueueTask(t, queue, types.TypeKnowledgeListDelete, old, "delete")
	enqueueTask(t, queue, types.TypeKnowledgeAutoTag, old, "auto-tag")
	enqueueTask(t, queue, types.TypeDataTableSummary, old, "table")
	enqueueTask(t, queue, types.TypeSummaryGeneration, old, "parse-summary")
	enqueueTask(t, queue, types.TypeSummaryGeneration,
		`{"tenant_id":7,"knowledge_id":"doc","attempt":1,"refresh":true}`, "independent-refresh")
	enqueueTask(t, queue, types.TypeDocumentProcess, `{"tenant_id":7,"knowledge_id":"doc"}`, "legacy")
	scheduleTask(t, queue, types.TypeQuestionGeneration, `{"tenant_id":7,"knowledge_id":"gone","attempt":9}`, "gone")
	scheduleTask(t, queue, types.TypeQuestionGeneration, old, "scheduled-old")
	ctx, cancel := context.WithCancel(context.Background())
	a.ScheduleKnowledgeCleanup(ctx, 7, map[string]int{"doc": 2, "gone": 0})
	cancel()
	waitForKnowledgeCleanup(t, a)
	pending, err := a.inspector.ListPendingTasks(types.QueueDefault)
	require.NoError(t, err)
	require.ElementsMatch(t,
		[]string{"new", "other-tenant", "other-doc", "delete", "independent-refresh"}, taskIDs(pending))
	scheduled, err := a.inspector.ListScheduledTasks(types.QueueDefault)
	require.NoError(t, err)
	require.Empty(t, scheduled)
}

func TestKnowledgeCleanupSignalsActiveBeforeDrainingRetry(t *testing.T) {
	a, queue, client := cleanupInspector(t)
	worker := asynq.NewServerFromRedisClient(client, asynq.Config{
		Concurrency: 1, Queues: map[string]int{types.QueueDefault: 1},
		TaskCheckInterval: 10 * time.Millisecond, DelayedTaskCheckInterval: time.Hour,
		RetryDelayFunc:  func(int, error, *asynq.Task) time.Duration { return time.Hour },
		ShutdownTimeout: time.Second, LogLevel: asynq.FatalLevel,
	})
	started := make(chan struct{})
	stopped := make(chan struct{})
	require.NoError(t, worker.Start(asynq.HandlerFunc(func(ctx context.Context, _ *asynq.Task) error {
		close(started)
		<-ctx.Done()
		close(stopped)
		return ctx.Err()
	})))
	t.Cleanup(worker.Shutdown)
	waitForAsynqCancellationSubscriber(t, client)
	enqueueTask(t, queue, types.TypeDocumentProcess, `{"tenant_id":7,"knowledge_id":"doc","attempt":2}`, "active")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	a.ScheduleKnowledgeCleanup(context.Background(), 7, map[string]int{"doc": 3})
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not receive cancellation")
	}
	waitForKnowledgeCleanup(t, a)
	_, err := a.inspector.GetTaskInfo(types.QueueDefault, "active")
	require.True(t, errors.Is(err, asynq.ErrTaskNotFound) || errors.Is(err, asynq.ErrQueueNotFound), "%v", err)
}

func TestKnowledgeCleanupCoalescesRequestsWhileBusy(t *testing.T) {
	a, queue, _ := cleanupInspector(t)
	enqueueTask(t, queue, types.TypeDocumentProcess, `{"tenant_id":7,"knowledge_id":"doc","attempt":2}`, "old")
	// Hold the worker busy. Scheduling must return without touching the backlog.
	a.cleanup.running = true
	a.ScheduleKnowledgeCleanup(context.Background(), 7, map[string]int{"doc": 3, "gone": 0})
	a.ScheduleKnowledgeCleanup(context.Background(), 7, map[string]int{"doc": 2, "gone": 2, "other": 4})
	require.Equal(t, cleanupTargets{{7, "doc"}: 3, {7, "gone"}: 0, {7, "other"}: 4}, a.cleanup.pending)
	_, err := a.inspector.GetTaskInfo(types.QueueDefault, "old")
	require.NoError(t, err)
	a.drainKnowledgeCleanup()
	_, err = a.inspector.GetTaskInfo(types.QueueDefault, "old")
	require.ErrorIs(t, err, asynq.ErrTaskNotFound)
}

func TestRuntimeTaskRetainsSelectedAttemptAndExcludesIndependentRefresh(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		info, err := projectRuntimeTask(&asynq.TaskInfo{
			State: asynq.TaskStatePending, Type: types.TypeSummaryGeneration,
			Payload: []byte(fmt.Sprintf(`{"tenant_id":7,"knowledge_id":"doc","attempt":3,"refresh":%t}`, refresh)),
		}, runtimeWorkerMetadata{})
		require.NoError(t, err)
		require.Equal(t, 3, info.ParseAttempt)
		require.Equal(t, !refresh, info.Allows(types.RuntimeTaskActionCancel))
	}
}
