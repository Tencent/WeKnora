package agent

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Cancel at the post-acquisition check so the scheduling window is deterministic.
type imageSlotCancelContext struct {
	context.Context
	cancel context.CancelFunc
	checks atomic.Int32
}

func (c *imageSlotCancelContext) Err() error {
	if c.checks.Add(1) == 2 {
		c.cancel()
	}
	return c.Context.Err()
}

type imageSlotWaitContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *imageSlotWaitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestDescribeImagesCancellationReleasesAcquiredSlot(t *testing.T) {
	var calls atomic.Int32
	engine := &AgentEngine{}
	engine.SetImageDescriber(func(context.Context, []byte, string) (string, error) {
		calls.Add(1)
		return "description", nil
	})
	const image = "data:image/png;base64,YQ=="

	// Each cancelled batch must leave the shared limiter usable by another tool.
	for range toolImageDescribeConcurrency {
		parent, cancel := context.WithCancel(t.Context())
		ctx := &imageSlotCancelContext{Context: parent, cancel: cancel}
		descriptions := engine.DescribeDataURIImages(ctx, []string{image})
		cancel()
		if len(descriptions) != 1 || descriptions[0] != "" {
			t.Fatalf("cancelled description = %q, want one empty result", descriptions)
		}
		if occupied := len(engine.imageDescribeSlots); occupied != 0 {
			t.Fatalf("cancelled batch retained %d image description slots", occupied)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("cancelled batches made %d VLM calls", calls.Load())
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	descriptions := engine.DescribeDataURIImages(ctx, []string{image})
	if len(descriptions) != 1 || descriptions[0] != "description" {
		t.Fatalf("subsequent description = %q, want description", descriptions)
	}
	if occupied := len(engine.imageDescribeSlots); occupied != 0 {
		t.Fatalf("completed batch retained %d image description slots", occupied)
	}
}

func TestDescribeImagesCancellationWhileWaitingPreservesOtherSlots(t *testing.T) {
	engine := &AgentEngine{}
	engine.SetImageDescriber(func(context.Context, []byte, string) (string, error) {
		t.Error("cancelled waiter must not call the VLM")
		return "", nil
	})
	for range toolImageDescribeConcurrency {
		engine.imageDescribeSlots <- struct{}{}
	}
	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &imageSlotWaitContext{Context: parent, waiting: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		engine.DescribeDataURIImages(ctx, []string{"data:image/png;base64,YQ=="})
	}()
	select {
	case <-ctx.waiting:
	case <-time.After(time.Second):
		t.Fatal("image batch did not wait for a slot")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancelled waiter did not return")
	}
	if occupied := len(engine.imageDescribeSlots); occupied != toolImageDescribeConcurrency {
		t.Fatalf("cancelled waiter changed other workers' slots: got %d, want %d",
			occupied, toolImageDescribeConcurrency)
	}
}
