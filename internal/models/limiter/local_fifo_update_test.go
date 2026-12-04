package limiter

import (
	"context"
	"testing"
	"time"
)

func TestLocalLimitChangePreservesFIFO(t *testing.T) {
	l := NewLocalLimiter()
	held, _ := l.Acquire(context.Background(), "fifo-retune", 1)
	defer held()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	old := make(chan func(), 1)
	newer := make(chan func(), 1)
	go func() { r, _ := l.Acquire(ctx, "fifo-retune", 1); old <- r }()
	wait := func(active, waiting int64, limit int) {
		t.Helper()
		for {
			stats, _ := l.(*localLimiter).RuntimeStats(ctx)
			if len(stats) == 1 && stats[0].Active == active && stats[0].Waiting == waiting && stats[0].Limit == limit {
				return
			}
			if ctx.Err() != nil {
				t.Fatal("runtime retune did not preserve active holders and queued callers")
			}
			time.Sleep(time.Millisecond)
		}
	}
	wait(1, 1, 1)
	go func() { r, _ := l.Acquire(ctx, "fifo-retune", 2); newer <- r }()
	var oldRelease func()
	select {
	case oldRelease = <-old:
		defer oldRelease()
	case <-ctx.Done():
		t.Fatal("raising the limit did not admit the older waiter first")
	}
	wait(2, 1, 2)
	select {
	case r := <-newer:
		r()
		t.Fatal("new caller bypassed the older holder")
	default:
	}
	oldRelease()
	select {
	case r := <-newer:
		defer r()
	case <-ctx.Done():
		t.Fatal("new caller did not proceed when a slot was released")
	}
}
