package router

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func providerLimitError(status int, hint string) error {
	return fmt.Errorf("batch index: %w", &api.HTTPError{
		StatusCode: status,
		Header:     http.Header{"Retry-After": {hint}},
	})
}

func TestIngestionRetryDelay(t *testing.T) {
	defaultDelay := 15 * time.Second
	for _, taskType := range []string{types.TypeDocumentProcess, types.TypeManualProcess, types.TypeFAQImport} {
		task := asynq.NewTask(taskType, nil)
		require.Equal(t, 2*time.Minute, ingestionRetryDelay(defaultDelay, providerLimitError(429, "120"), task))
		require.Equal(t, defaultDelay, ingestionRetryDelay(defaultDelay, providerLimitError(429, "2"), task))
		require.Equal(t, 5*time.Minute, ingestionRetryDelay(defaultDelay, providerLimitError(429, "3600"), task))
		require.Equal(t, defaultDelay, ingestionRetryDelay(defaultDelay, providerLimitError(429, "invalid"), task))
		require.Equal(t, defaultDelay, ingestionRetryDelay(defaultDelay, providerLimitError(401, "120"), task))
		date := time.Now().Add(2 * time.Minute).UTC().Format(http.TimeFormat)
		require.InDelta(t, 120, ingestionRetryDelay(defaultDelay, providerLimitError(429, date), task).Seconds(), 2)
	}
	attachment := asynq.NewTask(types.TypeTemporaryDocumentProcess, nil)
	require.Equal(t, defaultDelay, ingestionRetryDelay(defaultDelay, providerLimitError(429, "120"), attachment))
	wiki := asynq.NewTask(types.TypeWikiIngest, nil)
	require.Equal(t, wikiIngestRetryDelay, asynqRetryDelayFunc(1, service.ErrWikiIngestConcurrent, wiki))
}

func TestAsynqIngestionRetryUsesProviderDelay(t *testing.T) {
	mini := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	client := asynq.NewClientFromRedisClient(redisClient)
	t.Cleanup(func() {
		_ = client.Close()
		_ = redisClient.Close()
	})
	inspector := asynq.NewInspectorFromRedisClient(redisClient)
	worker := asynq.NewServerFromRedisClient(redisClient, asynq.Config{
		Concurrency:              1,
		Queues:                   map[string]int{types.QueueDefault: 1},
		TaskCheckInterval:        10 * time.Millisecond,
		DelayedTaskCheckInterval: time.Hour,
		RetryDelayFunc:           asynqRetryDelayFunc,
		ShutdownTimeout:          time.Second,
		LogLevel:                 asynq.FatalLevel,
	})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(provider.Close)
	mux := asynq.NewServeMux()
	mux.HandleFunc(types.TypeDocumentProcess, func(ctx context.Context, _ *asynq.Task) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, provider.URL, nil)
		if err != nil {
			return err
		}
		_, err = (api.Endpoint{Client: provider.Client()}).Do(req)
		if err != nil {
			return fmt.Errorf("batch index: %w", err)
		}
		return nil
	})
	require.NoError(t, worker.Start(mux))
	t.Cleanup(worker.Shutdown)
	started := time.Now()
	const taskID = "ingestion-provider-limit"
	_, err := client.Enqueue(asynq.NewTask(types.TypeDocumentProcess, nil),
		asynq.Queue(types.QueueDefault), asynq.TaskID(taskID), asynq.MaxRetry(1))
	require.NoError(t, err)
	waitForTaskState(t, inspector, taskID, asynq.TaskStateRetry)
	info, err := inspector.GetTaskInfo(types.QueueDefault, taskID)
	require.NoError(t, err)
	require.Equal(t, 1, info.Retried)
	// Redis stores process_at in whole seconds. Allow the sub-second truncation
	// but assert it schedules near the actual provider window, not the default.
	require.GreaterOrEqual(t, info.NextProcessAt.Sub(started), 119*time.Second)
}

func TestSyncIngestionRetryUsesProviderDelay(t *testing.T) {
	executor := NewSyncTaskExecutor()
	t.Cleanup(func() { executor.StopWithin(time.Second) })
	retryAt := make(chan time.Time, 1)
	firstFailureAt := make(chan time.Time, 1)
	executor.RegisterHandler(types.TypeDocumentProcess, func(ctx context.Context, _ *asynq.Task) error {
		retried, _, _ := types.TaskRetryMetadataFromContext(ctx)
		if retried == 0 {
			firstFailureAt <- time.Now()
			return providerLimitError(http.StatusTooManyRequests, "6")
		}
		retryAt <- time.Now()
		return nil
	})
	_, err := executor.Enqueue(asynq.NewTask(types.TypeDocumentProcess, nil), asynq.MaxRetry(1))
	require.NoError(t, err)
	var failed time.Time
	select {
	case failed = <-firstFailureAt:
	case <-time.After(3 * time.Second):
		t.Fatal("initial attempt did not run")
	}
	select {
	case next := <-retryAt:
		require.GreaterOrEqual(t, next.Sub(failed), 6*time.Second)
	case <-time.After(10 * time.Second):
		t.Fatal("delayed retry did not run")
	}
}
