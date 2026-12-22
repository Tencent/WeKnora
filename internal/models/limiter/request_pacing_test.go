package limiter

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestRedisRequestPacingSharesBudgetAcrossLimiters(t *testing.T) {
	first, server, client := newTestLimiter(t, time.Minute, time.Millisecond)
	second := &redisLimiter{rdb: client}
	ctx := t.Context()
	const interval = time.Second

	if wait, err := first.reserveRequest(ctx, "model-a", interval); err != nil || wait != 0 {
		t.Fatalf("first request got wait=%v, err=%v", wait, err)
	}
	if wait, err := second.reserveRequest(ctx, "model-a", interval); err != nil || wait != interval {
		t.Fatalf("second limiter got wait=%v, err=%v, want %v", wait, err, interval)
	}
	if wait, err := second.reserveRequest(ctx, "model-b", interval); err != nil || wait != 0 {
		t.Fatalf("other model got wait=%v, err=%v", wait, err)
	}
	server.FastForward(interval)
	if wait, err := second.reserveRequest(ctx, "model-a", interval); err != nil || wait != 0 {
		t.Fatalf("after the interval got wait=%v, err=%v", wait, err)
	}
}

func TestLocalRequestPacingResumesAfterInterval(t *testing.T) {
	// Setting the concurrency limit to zero still permits request pacing.
	SetGovernor(NewLocalLimiter(), 0)
	t.Cleanup(func() { SetGovernor(nil, 0) })
	synctest.Test(t, func(t *testing.T) {
		ctx := types.WithBackgroundTask(t.Context())
		if err := WaitForRequest(ctx, "model-a", 60); err != nil {
			t.Fatal(err)
		}
		short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		defer cancel()
		if err := WaitForRequest(short, "model-a", 60); err != context.DeadlineExceeded {
			t.Fatalf("waiting with a deadline got %v", err)
		}
		start := time.Now()
		if err := WaitForRequest(ctx, "model-a", 60); err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(start); elapsed != 500*time.Millisecond {
			t.Errorf("wait after a cancelled request = %v, want 500ms", elapsed)
		}
	})
}
