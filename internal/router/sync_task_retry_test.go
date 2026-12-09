package router

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestSyncTaskExecutorInjectsRetryMetadata(t *testing.T) {
	executor := NewSyncTaskExecutor()
	observed := make(chan [2]int, 1)
	executor.RegisterHandler("test:retry-metadata", func(ctx context.Context, _ *asynq.Task) error {
		retried, maxRetry, ok := types.TaskRetryMetadataFromContext(ctx)
		if !ok {
			observed <- [2]int{-1, -1}
			return nil
		}
		observed <- [2]int{retried, maxRetry}
		return nil
	})

	task := asynq.NewTask("test:retry-metadata", nil)
	if _, err := executor.Enqueue(task, asynq.MaxRetry(3)); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	select {
	case got := <-observed:
		if got != [2]int{0, 3} {
			t.Fatalf("retry metadata = %v, want [0 3]", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for sync task")
	}
}

func TestSyncTaskExecutorCancelsKnowledgeWithoutRetryOrFinalFailure(t *testing.T) {
	executor := NewSyncTaskExecutor()
	started := make(chan context.Context, 1)
	failed := make(chan struct{}, 1)
	executor.RegisterHandler(types.TypeDocumentProcess, func(ctx context.Context, _ *asynq.Task) error {
		started <- ctx
		<-ctx.Done()
		return asynq.SkipRetry
	})
	executor.SetFinalFailureHook(func(context.Context, *asynq.Task, error) {
		failed <- struct{}{}
	})

	task := asynq.NewTask(types.TypeDocumentProcess, []byte(`{"knowledge_id":"document"}`))
	_, err := executor.Enqueue(task, asynq.TaskID("running"))
	require.NoError(t, err)
	_, err = executor.Enqueue(task, asynq.TaskID("scheduled"), asynq.ProcessIn(time.Hour))
	require.NoError(t, err)

	var worker context.Context
	select {
	case worker = <-started:
	case <-time.After(time.Second):
		t.Fatal("document worker did not start")
	}
	_, cancelled, err := executor.CancelTasksForKnowledge(context.Background(), "another-document")
	require.NoError(t, err)
	require.Zero(t, cancelled)
	require.NoError(t, worker.Err())

	_, cancelled, err = executor.CancelTasksForKnowledge(context.Background(), "document")
	require.NoError(t, err)
	require.Equal(t, 2, cancelled)
	require.ErrorIs(t, worker.Err(), context.Canceled)
	require.Eventually(t, func() bool {
		executor.mu.RLock()
		defer executor.mu.RUnlock()
		return len(executor.pendingIDs) == 0
	}, time.Second, 5*time.Millisecond)
	require.Empty(t, failed)
	require.Empty(t, started)
}
