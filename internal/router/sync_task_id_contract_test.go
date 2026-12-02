package router

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestSyncTaskExecutorHonorsExplicitTaskIdentity(t *testing.T) {
	executor := NewSyncTaskExecutor()
	release := make(chan struct{})
	defer close(release)
	executor.RegisterHandler("identity", func(context.Context, *asynq.Task) error {
		<-release
		return nil
	})
	info, err := executor.Enqueue(asynq.NewTask("identity", nil,
		asynq.TaskID("embedded"), asynq.MaxRetry(0)), asynq.TaskID("chosen"))
	require.NoError(t, err)
	require.Equal(t, "chosen", info.ID)
}

func TestSyncTaskExecutorRejectsDuplicateIdentity(t *testing.T) {
	executor := NewSyncTaskExecutor()
	release := make(chan struct{})
	defer close(release)
	executor.RegisterHandler("identity", func(context.Context, *asynq.Task) error {
		<-release
		return nil
	})
	task := asynq.NewTask("identity", nil, asynq.TaskID("same"), asynq.MaxRetry(0))
	_, err := executor.Enqueue(task)
	require.NoError(t, err)
	_, err = executor.Enqueue(task)
	require.ErrorIs(t, err, asynq.ErrTaskIDConflict)
}

func TestSyncTaskExecutorReservesIdentityAtomically(t *testing.T) {
	executor := NewSyncTaskExecutor()
	release := make(chan struct{})
	defer close(release)
	executor.RegisterHandler("identity", func(context.Context, *asynq.Task) error {
		<-release
		return nil
	})
	const contenders = 16
	results := make(chan error, contenders)
	var group sync.WaitGroup
	for range contenders {
		group.Go(func() {
			_, err := executor.Enqueue(asynq.NewTask("identity", nil,
				asynq.TaskID("concurrent"), asynq.Queue("wiki"), asynq.MaxRetry(0)))
			results <- err
		})
	}
	group.Wait()
	close(results)
	accepted, duplicates := 0, 0
	for err := range results {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, asynq.ErrTaskIDConflict):
			duplicates++
		default:
			t.Fatalf("unexpected enqueue error: %v", err)
		}
	}
	require.Equal(t, 1, accepted)
	require.Equal(t, contenders-1, duplicates)
}
