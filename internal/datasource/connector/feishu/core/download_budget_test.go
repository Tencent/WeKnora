package core

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/feishusafety"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"golang.org/x/time/rate"
)

func TestBinaryRateWaitBudgetClassifiedBeforeDeadline(t *testing.T) {
	var calls atomic.Int64
	server, cfg := retryTestServer("/binary", func(http.ResponseWriter, *http.Request) { calls.Add(1) })
	defer server.Close()
	client := NewClient(cfg)
	client.downloadTimeout = time.Hour
	client.policy = &appPolicy{
		limiter:     rate.NewLimiter(rate.Every(24*time.Hour), 1),
		requestGate: make(chan struct{}, 1), now: time.Now, sleep: sleepCtx,
	}
	require.True(t, client.policy.limiter.Allow(), "consume the initial token")
	ctx := t.Context()
	data, err := client.doRequestBytes(ctx, "download_drive_file", http.MethodGet,
		"/binary", nil, false, true, 1024)
	require.Nil(t, data)
	require.NoError(t, ctx.Err(), "a predicted rate wait must not cancel the caller")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorIs(t, err, ErrTransient)
	meta := FeishuErrorItemMeta(err, nil)
	require.Equal(t, "transient", meta["feishu_error_category"])
	require.Equal(t, "feishu_timeout", meta["error_reason_code"])
	require.Equal(t, "download_drive_file", meta["feishu_operation"])
	require.Zero(t, calls.Load(), "do not send a request when admission exceeds the local budget")
	require.Zero(t, client.policy.retryCount.Load(), "classification must not add retries")
}

func TestBinaryRateWaitBudgetPreservesCallerEnd(t *testing.T) {
	for _, kind := range []string{"cancelled", "expired", "future_deadline"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			want := context.Canceled
			if kind != "cancelled" {
				cancel()
				deadline := time.Now().Add(-time.Hour)
				if kind == "future_deadline" {
					deadline = time.Now().Add(time.Hour)
				}
				ctx, cancel = context.WithDeadline(t.Context(), deadline)
				want = context.DeadlineExceeded
			}
			defer cancel()
			if kind == "cancelled" {
				cancel()
			}
			client := NewClient(&Config{BaseURL: "https://unused.invalid", AppID: uuid.NewString()})
			client.downloadTimeout = 24 * time.Hour
			client.policy = &appPolicy{
				limiter:     rate.NewLimiter(rate.Every(48*time.Hour), 1),
				requestGate: make(chan struct{}, 1), now: time.Now, sleep: sleepCtx,
			}
			require.True(t, client.policy.limiter.Allow())
			data, err := client.doRequestBytes(ctx, "download_drive_file", http.MethodGet,
				"/binary", nil, false, true, 1024)
			require.Nil(t, data)
			require.ErrorIs(t, err, want)
			require.NotErrorIs(t, err, ErrTransient, "caller cancellation must not become retryable source failure")
			if kind == "future_deadline" {
				require.NoError(t, ctx.Err(), "the caller owns this still-live deadline")
			}
		})
	}
}

func TestBinaryRateWaitBudgetDoesNotReclassifySafetyDeadline(t *testing.T) {
	client := NewClient(&Config{BaseURL: "https://unused.invalid", AppID: uuid.NewString()})
	closed := errors.Join(feishusafety.ErrClosed, context.DeadlineExceeded)
	client.policy = &appPolicy{
		limiter: rate.NewLimiter(rate.Inf, 1), requestGate: make(chan struct{}, 1), now: time.Now,
		sleep: func(context.Context, time.Duration) error { return closed },
	}
	client.policy.extendCooldown(time.Hour)
	data, err := client.doRequestBytes(t.Context(), "download_drive_file", http.MethodGet,
		"/binary", nil, false, true, 1024)
	require.Nil(t, data)
	require.ErrorIs(t, err, feishusafety.ErrClosed)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NotErrorIs(t, err, ErrTransient, "a safety refusal must not be normalized as a local budget")
	require.Zero(t, client.policy.retryCount.Load())
}

func TestBinaryDownloadContinuesPastMetadataDeadline(t *testing.T) {
	server, cfg := retryTestServer("/binary", func(w http.ResponseWriter, r *http.Request) {
		for range 8 {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(20 * time.Millisecond):
			}
			if _, err := w.Write([]byte("source")); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	})
	defer server.Close()
	client := NewClient(cfg)
	client.httpClient.Timeout = 50 * time.Millisecond
	client.downloadTimeout = 2 * time.Second
	client.downloadIdleTimeout = 500 * time.Millisecond
	client.retry.maxRetries = 0
	data, err := client.doRequestBytes(t.Context(), "download_drive_file", http.MethodGet,
		"/binary", nil, false, true, 1024)
	require.NoError(t, err)
	require.Equal(t, "sourcesourcesourcesourcesourcesourcesourcesource", string(data))
	require.Equal(t, 50*time.Millisecond, client.httpClient.Timeout)
	_, err = client.doRequestBytes(t.Context(), "metadata", http.MethodGet, "/binary", nil, false, false, 0)
	require.Error(t, err, "metadata must keep the shorter shared client budget")
}

func TestBinaryDownloadIdleDeadlineRefusesHeadersAndPartialBody(t *testing.T) {
	for _, body := range []bool{false, true} {
		name := "headers"
		if body {
			name = "partial_body"
		}
		t.Run(name, func(t *testing.T) {
			server, cfg := retryTestServer("/binary", func(w http.ResponseWriter, r *http.Request) {
				if body {
					_, _ = w.Write([]byte("incomplete"))
					w.(http.Flusher).Flush()
				}
				<-r.Context().Done()
			})
			defer server.Close()
			client := NewClient(cfg)
			client.downloadTimeout = 2 * time.Second
			client.downloadIdleTimeout = 50 * time.Millisecond
			client.retry.maxRetries = 0
			data, err := client.doRequestBytes(t.Context(), "download_drive_file", http.MethodGet,
				"/binary", nil, false, true, 1024)
			require.Nil(t, data)
			require.ErrorIs(t, err, context.DeadlineExceeded)
			require.ErrorIs(t, err, ErrTransient)
			require.Equal(t, "feishu_timeout", FeishuErrorItemMeta(err, nil)["error_reason_code"])
		})
	}
}

func TestBinaryDownloadTotalBudgetCannotBeExtendedByProgress(t *testing.T) {
	server, cfg := retryTestServer("/binary", func(w http.ResponseWriter, r *http.Request) {
		for {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
			if _, err := w.Write([]byte("x")); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	})
	defer server.Close()
	client := NewClient(cfg)
	client.downloadTimeout = 100 * time.Millisecond
	client.downloadIdleTimeout = time.Second
	data, err := client.doRequestBytes(t.Context(), "download_drive_file", http.MethodGet,
		"/binary", nil, false, true, 1024)
	require.Nil(t, data)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Equal(t, "transient", FeishuErrorItemMeta(err, nil)["feishu_error_category"])
}

func TestBinaryDownloadPreservesCallerCancellation(t *testing.T) {
	started := make(chan struct{})
	server, cfg := retryTestServer("/binary", func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	})
	defer server.Close()
	client := NewClient(cfg)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { <-started; cancel() }()
	data, err := client.doRequestBytes(ctx, "download_drive_file", http.MethodGet,
		"/binary", nil, false, true, 1024)
	require.Nil(t, data)
	require.ErrorIs(t, err, context.Canceled)
}

func TestBinaryIdleDeadlineKeepsIndependentSourceHealthy(t *testing.T) {
	redisServer := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() { _ = rdb.Close(); feishusafety.InstallDefault(nil) })
	guardConfig := feishusafety.DefaultConfig()
	guardConfig.Namespace = uuid.NewString()
	guard, err := feishusafety.New(rdb, guardConfig)
	require.NoError(t, err)
	require.NoError(t, rdb.Set(t.Context(), guard.PermitKey(), guard.Fingerprint(), time.Minute).Err())
	feishusafety.InstallDefault(guard)
	server, cfg := retryTestServer("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthy" {
			_, _ = w.Write([]byte("complete-source"))
			return
		}
		_, _ = w.Write([]byte("incomplete"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	defer server.Close()
	client := NewClient(cfg)
	client.downloadIdleTimeout = 100 * time.Millisecond
	client.retry.maxRetries = 0
	data, err := client.doRequestBytes(feishusafety.WithScope(t.Context(), "source-a"),
		"download_drive_file", http.MethodGet, "/stalled", nil, false, true, 1024)
	require.Nil(t, data)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NoError(t, guard.Check(t.Context()))
	data, err = client.doRequestBytes(feishusafety.WithScope(t.Context(), "source-b"),
		"download_drive_file", http.MethodGet, "/healthy", nil, false, true, 1024)
	require.NoError(t, err)
	require.Equal(t, "complete-source", string(data))
}
