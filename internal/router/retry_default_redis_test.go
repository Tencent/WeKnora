package router

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// retryStubSettings answers the one method the retry defaulting reads. The
// embedded interface covers the rest of the CRUD surface the resolver never
// touches here.
type retryStubSettings struct {
	interfaces.SystemSettingService
	value int64
}

func (s retryStubSettings) GetInt(context.Context, string, string, int64) int64 {
	return s.value
}

// redisForRetryDefaults connects to a real Redis, because these cases are about
// what asynq actually does with the injected option — a fake client would only
// echo the option back.
func redisForRetryDefaults(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("WEKNORA_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set WEKNORA_TEST_REDIS_ADDR to run the retry-default integration tests")
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Ping(context.Background()).Err())
	return client
}

// retryDefaultFixture starts a worker for one handler and collects how many
// times it ran, so a test can tell "archived after the first failure" from
// "still retrying".
func retryDefaultFixture(t *testing.T, redisClient *redis.Client, taskType string) func() int32 {
	t.Helper()
	probeErr := errors.New("probe handler always fails")
	mux := asynq.NewServeMux()
	var calls atomic.Int32
	mux.HandleFunc(taskType, func(context.Context, *asynq.Task) error {
		calls.Add(1)
		return probeErr
	})
	worker := asynq.NewServerFromRedisClient(redisClient, asynq.Config{
		Concurrency: 1,
		Queues:      map[string]int{"default": 1},
		LogLevel:    asynq.FatalLevel,
	})
	require.NoError(t, worker.Start(mux))
	t.Cleanup(func() {
		worker.Shutdown()
		// Leave the shared Redis instance as we found it.
		inspector := asynq.NewInspectorFromRedisClient(redisClient)
		_, _ = inspector.DeleteAllPendingTasks("default")
		_, _ = inspector.DeleteAllScheduledTasks("default")
		_, _ = inspector.DeleteAllRetryTasks("default")
		_, _ = inspector.DeleteAllArchivedTasks("default")
	})
	return calls.Load
}

// TestRetryDefaultZeroArchivesOnFirstFailureInAsynq pins the deployment-level
// default of 0 against a real asynq server: the task must run once and land in
// the archive, not schedule a retry.
//
// Everything before this test only proved the option reaches the client. What a
// "0 retries" default actually does to a failing task is decided by asynq.
func TestRetryDefaultZeroArchivesOnFirstFailureInAsynq(t *testing.T) {
	redisClient := redisForRetryDefaults(t)
	const taskType = "probe:retry-default-zero"
	calls := retryDefaultFixture(t, redisClient, taskType)

	rawClient := asynq.NewClientFromRedisClient(redisClient)
	t.Cleanup(func() { _ = rawClient.Close() })
	enqueuer := NewRetryDefaultingEnqueuer(rawClient, retryStubSettings{value: 0})

	_, err := enqueuer.Enqueue(asynq.NewTask(taskType, []byte(`{"probe":true}`)))
	require.NoError(t, err)

	inspector := asynq.NewInspectorFromRedisClient(redisClient)
	require.Eventually(t, func() bool {
		info, err := inspector.GetQueueInfo("default")
		return err == nil && info.Archived == 1
	}, 15*time.Second, 50*time.Millisecond,
		"a default of 0 must archive the task on its first failure instead of retrying")

	info, err := inspector.GetQueueInfo("default")
	require.NoError(t, err)
	require.EqualValues(t, 1, calls(), "the handler must run exactly once")
	require.Zero(t, info.Retry, "no retry may be scheduled when the default is 0")
	require.Zero(t, info.Pending)
}

// TestRetryDefaultDoesNotOverrideExplicitValueInAsynq is the other half: a task
// that carries its own MaxRetry must keep retrying even when the deployment
// default is 0. A decorator that overwrote explicit values would archive it.
func TestRetryDefaultDoesNotOverrideExplicitValueInAsynq(t *testing.T) {
	redisClient := redisForRetryDefaults(t)
	const taskType = "probe:retry-explicit"
	calls := retryDefaultFixture(t, redisClient, taskType)

	rawClient := asynq.NewClientFromRedisClient(redisClient)
	t.Cleanup(func() { _ = rawClient.Close() })
	enqueuer := NewRetryDefaultingEnqueuer(rawClient, retryStubSettings{value: 0})

	_, err := enqueuer.Enqueue(
		asynq.NewTask(taskType, []byte(`{"probe":true}`), asynq.MaxRetry(2)))
	require.NoError(t, err)

	inspector := asynq.NewInspectorFromRedisClient(redisClient)
	require.Eventually(t, func() bool {
		info, err := inspector.GetQueueInfo("default")
		return err == nil && info.Retry >= 1
	}, 15*time.Second, 50*time.Millisecond,
		"an explicit MaxRetry must survive the deployment default of 0")

	info, err := inspector.GetQueueInfo("default")
	require.NoError(t, err)
	require.Zero(t, info.Archived, "the task must be retried, not archived, on its first failure")
	require.Zero(t, info.Pending)
	require.GreaterOrEqual(t, calls(), int32(1))
}
