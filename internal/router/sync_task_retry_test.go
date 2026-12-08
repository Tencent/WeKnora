package router

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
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

// A default of 0 means "no retry": the task runs once and the final-failure
// hook — the Lite equivalent of the asynq dead-letter callback that archives
// the task and marks the knowledge failed — fires on that first failure.
func TestSyncTaskExecutorDefaultMaxRetryZeroArchivesOnFirstFailure(t *testing.T) {
	boom := errors.New("boom")
	executor, calls, hook := newFailingExecutor("test:default-zero", boom)
	executor.WithMaxRetryResolver(func(context.Context, string) int { return 0 })

	task := asynq.NewTask("test:default-zero", []byte("p"))
	_, err := executor.Enqueue(task)
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	got := waitFinalFailure(t, hook)
	if calls.Load() != 1 {
		t.Fatalf("handler ran %d times, want exactly 1 with maxRetry=0", calls.Load())
	}
	if !errors.Is(got.err, boom) {
		t.Fatalf("hook error = %v, want %v", got.err, boom)
	}
	select {
	case extra := <-hook:
		t.Fatalf("final-failure hook called twice: %v", extra.err)
	case <-time.After(100 * time.Millisecond):
	}
}

// The resolver value must also reach the retry metadata handlers read, so the
// "last attempt" decision matches what the executor actually does.
func TestSyncTaskExecutorDefaultMaxRetryReachesMetadata(t *testing.T) {
	executor := NewSyncTaskExecutor()
	observed := make(chan [2]int, 1)
	executor.RegisterHandler("test:default-metadata", func(ctx context.Context, _ *asynq.Task) error {
		_, maxRetry, ok := types.TaskRetryMetadataFromContext(ctx)
		if !ok {
			observed <- [2]int{-1, -1}
			return nil
		}
		observed <- [2]int{0, maxRetry}
		return nil
	})
	executor.WithMaxRetryResolver(func(context.Context, string) int { return 0 })

	if _, err := executor.Enqueue(asynq.NewTask("test:default-metadata", nil)); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	select {
	case got := <-observed:
		if got != [2]int{0, 0} {
			t.Fatalf("retry metadata = %v, want [0 0]", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for sync task")
	}
}
