package limiter

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type failingAdmissionLimiter struct{}

func (failingAdmissionLimiter) Acquire(context.Context, string, int) (func(), error) {
	return nil, errors.New("private redis endpoint and credential must not escape")
}

func TestRequiredAdmissionRejectsUnverifiedCapacity(t *testing.T) {
	t.Cleanup(func() { SetGovernor(nil, 0) })
	for _, tc := range []struct {
		name    string
		backend ModelConcurrencyLimiter
		limit   int
		model   string
	}{
		{"missing governor", nil, 1, "model"},
		{"disabled limit", NewLocalLimiter(), 0, "model"},
		{"empty model", NewLocalLimiter(), 1, ""},
		{"missing redis client", NewRedisLimiter(nil), 1, "model"},
		{"backend error", failingAdmissionLimiter{}, 1, "model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			SetGovernor(tc.backend, tc.limit)
			parent := t.Context()
			ctx := WithRequiredAdmission(parent)
			release, err := AcquireNamedN(ctx, tc.model, "model", 0)
			require.ErrorIs(t, err, ErrAdmissionUnavailable)
			require.Equal(t, ErrAdmissionUnavailable.Error(), err.Error())
			require.NotNil(t, release)
			release()
			release()
			require.True(t, types.IsBackgroundTask(ctx))
			require.False(t, types.IsBackgroundTask(parent))
			release, err = AcquireNamedN(types.WithBackgroundTask(parent), tc.model, "model", 0)
			require.NoError(t, err, "ordinary background fail-open policy is retained")
			release()
		})
	}
}

func TestRequiredAdmissionRedisFailureDoesNotBecomeSuccess(t *testing.T) {
	l, server, _ := newTestLimiter(t, time.Minute, time.Millisecond)
	server.SetError("ERR synthetic admission outage")
	t.Cleanup(func() { SetGovernor(nil, 0) })
	SetGovernor(l, 1)
	release, err := AcquireNamedN(WithRequiredAdmission(t.Context()), "model", "model", 0)
	require.ErrorIs(t, err, ErrAdmissionUnavailable)
	release()
	server.SetError("")
	release, err = AcquireNamedN(WithRequiredAdmission(t.Context()), "model", "model", 0)
	require.NoError(t, err)
	release()
}

func TestRequiredAdmissionCanceledWaitersReleaseTheirReservation(t *testing.T) {
	t.Cleanup(func() { SetGovernor(nil, 0) })
	for _, kind := range []string{"local", "redis"} {
		t.Run(kind, func(t *testing.T) {
			l := NewLocalLimiter()
			if kind == "redis" {
				l, _, _ = newTestLimiter(t, time.Minute, time.Millisecond)
			}
			SetGovernor(l, 1)
			ctx := WithRequiredAdmission(t.Context())
			held, err := AcquireNamedN(ctx, "model", "model", 0)
			require.NoError(t, err)
			wait, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
			defer cancel()
			release, err := AcquireNamedN(wait, "model", "model", 0)
			require.ErrorIs(t, err, context.DeadlineExceeded)
			release()
			held()
			held()
			next, stop := context.WithTimeout(ctx, time.Second)
			defer stop()
			release, err = AcquireNamedN(next, "model", "model", 0)
			require.NoError(t, err, "canceled FIFO reservation must not strand later work")
			release()
		})
	}
}

func TestRequiredAdmissionLiveRedisClosedConnection(t *testing.T) {
	addr := os.Getenv("MODEL_GOVERNOR_REDIS_ADDR")
	if addr == "" {
		require.NotEqual(t, "1", os.Getenv("REQUIRE_MODEL_GOVERNOR_REDIS"), "required Redis fixture missing")
		t.Skip("live isolated Redis not configured")
	}
	host, _, err := net.SplitHostPort(addr)
	require.NoError(t, err)
	require.True(t, host == "localhost" || net.ParseIP(host).IsLoopback(), "isolated loopback Redis only")
	client := redis.NewClient(&redis.Options{Addr: addr, DB: 15, DialTimeout: time.Second})
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Ping(t.Context()).Err())
	SetGovernor(NewRedisLimiter(client), 1)
	t.Cleanup(func() { SetGovernor(nil, 0) })
	ctx := WithRequiredAdmission(t.Context())
	release, err := AcquireNamedN(ctx, t.Name(), "fixture", 0)
	require.NoError(t, err)
	release()
	require.NoError(t, client.Close())
	release, err = AcquireNamedN(ctx, t.Name(), "fixture", 0)
	require.ErrorIs(t, err, ErrAdmissionUnavailable)
	release()
}
