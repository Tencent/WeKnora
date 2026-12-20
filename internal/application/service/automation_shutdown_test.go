package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestAutomationStartIsIdempotentAndStopWithinDrainsGracefully(t *testing.T) {
	f := newAutomationFixture(t)
	f.svc.Configure(AutomationConfig{Tick: 20 * time.Millisecond})

	inFlightStarted := make(chan struct{})
	releaseRun := make(chan struct{})
	f.sessions.run = func(ctx context.Context, _ *types.QARequest, bus *event.EventBus) error {
		close(inFlightStarted)
		<-releaseRun
		return complete(ctx, bus, event.AgentCompleteData{FinalAnswer: "finished cleanly"})
	}

	a := f.create(t, types.AutomationPatch{})
	run, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)

	// Calling Start twice must be idempotent.
	f.svc.Start(context.Background())
	f.svc.Start(context.Background())

	select {
	case <-inFlightStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for automation run to start")
	}

	stopDone := make(chan struct{})
	go func() {
		defer close(stopDone)
		f.svc.StopWithin(3 * time.Second)
	}()

	// Let the in-flight run complete naturally while StopWithin is draining.
	time.Sleep(50 * time.Millisecond)
	close(releaseRun)

	select {
	case <-stopDone:
	case <-time.After(3 * time.Second):
		t.Fatal("StopWithin did not return after in-flight run completed")
	}

	// The run must succeed (never misclassified as failed / consecutive_failures++).
	var got types.AutomationRun
	require.NoError(t, f.db.Where("id = ?", run.ID).First(&got).Error)
	require.Equal(t, types.AutomationRunSucceeded, got.Status)
	require.Equal(t, "finished cleanly", got.Answer)
	require.Equal(t, 0, f.reload(t, a.ID).ConsecutiveFailures)

	// After StopWithin, newly queued runs must NOT be claimed until restarted.
	f.now = f.now.Add(time.Minute)
	queued, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)
	time.Sleep(80 * time.Millisecond)
	var after types.AutomationRun
	require.NoError(t, f.db.Where("id = ?", queued.ID).First(&after).Error)
	require.Equal(t, types.AutomationRunQueued, after.Status)
}

func TestAutomationStopWithinReturnsOnBudgetWithoutFailingActiveRun(t *testing.T) {
	f := newAutomationFixture(t)
	f.svc.Configure(AutomationConfig{Tick: 20 * time.Millisecond})

	inFlightStarted := make(chan struct{})
	releaseRun := make(chan struct{})
	f.sessions.run = func(ctx context.Context, _ *types.QARequest, bus *event.EventBus) error {
		close(inFlightStarted)
		<-releaseRun
		return complete(ctx, bus, event.AgentCompleteData{FinalAnswer: "slow-but-ok"})
	}

	a := f.create(t, types.AutomationPatch{})
	run, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)

	f.svc.Start(context.Background())
	select {
	case <-inFlightStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for slow run to start")
	}

	// StopWithin must bound shutdown at timeout rather than hanging forever.
	start := time.Now()
	f.svc.StopWithin(60 * time.Millisecond)
	elapsed := time.Since(start)
	require.Less(t, elapsed, time.Second, "StopWithin exceeded budget")

	// The active run must NOT have been force-cancelled into failed status.
	var mid types.AutomationRun
	require.NoError(t, f.db.Where("id = ?", run.ID).First(&mid).Error)
	require.Equal(t, types.AutomationRunRunning, mid.Status)
	require.Equal(t, 0, f.reload(t, a.ID).ConsecutiveFailures)

	// Release run so background drain goroutine completes before DB cleanup.
	close(releaseRun)
	require.Eventually(t, func() bool {
		var done types.AutomationRun
		return f.db.Where("id = ?", run.ID).First(&done).Error == nil &&
			done.Status == types.AutomationRunSucceeded
	}, 3*time.Second, 15*time.Millisecond)
}
