package handler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func shanghaiLocation(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	return loc
}

func mustExecutionWindow(t *testing.T, spec, tz string) *types.ExecutionWindow {
	t.Helper()
	window, err := types.ParseExecutionWindow(spec, tz)
	require.NoError(t, err)
	return window
}

// The pure core: rows with a scheduled task due exactly at the next opening
// are marked with the window and lose their backlog stall verdict; terminal
// rows, rows without scheduled work, and rows scheduled for another instant
// are left alone.
func TestMarkDeferredWindowWork(t *testing.T) {
	loc := shanghaiLocation(t)
	window := mustExecutionWindow(t, "22:00-04:00", "Asia/Shanghai")
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, loc) // closed
	nextOpen := time.Date(2026, 12, 17, 22, 0, 0, 0, loc)

	rows := []*types.Knowledge{
		{ID: "deferred", ParseStatus: types.ParseStatusFinalizing},
		{ID: "processing-deferred", ParseStatus: types.ParseStatusProcessing},
		{ID: "other-time", ParseStatus: types.ParseStatusFinalizing},
		{ID: "no-work", ParseStatus: types.ParseStatusFinalizing},
		{ID: "summary-refresh", ParseStatus: types.ParseStatusCompleted, SummaryStatus: types.SummaryStatusPending},
		{ID: "completed", ParseStatus: types.ParseStatusCompleted, SummaryStatus: types.SummaryStatusCompleted},
		{ID: "failed", ParseStatus: types.ParseStatusFailed},
		{ID: "cancelled", ParseStatus: types.ParseStatusCancelled},
		nil,
	}
	var scheduled types.ScheduledWork
	scheduled.AddKnowledge("deferred", nextOpen)
	scheduled.AddKnowledge("processing-deferred", nextOpen)
	scheduled.AddKnowledge("other-time", nextOpen.Add(-time.Hour))
	scheduled.AddKnowledge("summary-refresh", nextOpen)
	scheduled.AddKnowledge("completed", nextOpen)
	scheduled.AddKnowledge("failed", nextOpen)
	scheduled.AddKnowledge("cancelled", nextOpen)
	for _, k := range rows {
		if k != nil {
			k.StallState = types.StallStateQueued
		}
	}

	markDeferredWindowWork(rows, window, scheduled, now)

	require.NotNil(t, rows[0].DeferredUntil)
	assert.Equal(t, nextOpen, *rows[0].DeferredUntil)
	assert.Equal(t, "22:00-04:00", rows[0].ExecutionWindow)
	assert.Empty(t, rows[0].StallState, "waiting for the window is not backlog")
	require.NotNil(t, rows[1].DeferredUntil)
	assert.Nil(t, rows[2].DeferredUntil)
	assert.Nil(t, rows[3].DeferredUntil)
	require.NotNil(t, rows[4].DeferredUntil, "a completed document refreshing its summary can wait for the window")
	assert.Nil(t, rows[5].DeferredUntil)
	assert.Nil(t, rows[6].DeferredUntil, "failed rows are never reported as waiting")
	assert.Nil(t, rows[7].DeferredUntil, "cancelled rows are never reported as waiting")
	assert.Equal(t, types.StallStateQueued, rows[2].StallState, "unrelated rows keep their verdict")
}

func TestMarkDeferredWindowWorkLeavesOpenAndDisabledWindowsAlone(t *testing.T) {
	loc := shanghaiLocation(t)
	window := mustExecutionWindow(t, "22:00-04:00", "Asia/Shanghai")
	nextOpen := time.Date(2026, 12, 17, 22, 0, 0, 0, loc)
	newRow := func() *types.Knowledge {
		return &types.Knowledge{ID: "k", ParseStatus: types.ParseStatusFinalizing, StallState: types.StallStateQueued}
	}

	var scheduled types.ScheduledWork
	scheduled.AddKnowledge("k", nextOpen)

	open := []*types.Knowledge{newRow()}
	markDeferredWindowWork(open, window, scheduled, time.Date(2026, 12, 17, 23, 0, 0, 0, loc))
	assert.Nil(t, open[0].DeferredUntil)
	assert.Equal(t, types.StallStateQueued, open[0].StallState)

	disabled := []*types.Knowledge{newRow()}
	markDeferredWindowWork(disabled, &types.ExecutionWindow{}, scheduled, time.Date(2026, 12, 17, 10, 0, 0, 0, loc))
	assert.Nil(t, disabled[0].DeferredUntil)

	noWindow := []*types.Knowledge{newRow()}
	markDeferredWindowWork(noWindow, nil, scheduled, time.Date(2026, 12, 17, 10, 0, 0, 0, loc))
	assert.Nil(t, noWindow[0].DeferredUntil)
}

type staticHandlerWindowSource struct {
	cfg *types.ExecutionWindowConfig
}

func (s staticHandlerWindowSource) Current(context.Context) *types.ExecutionWindowConfig {
	return s.cfg
}

type fakeScheduledProbe struct {
	work  types.ScheduledWork
	err   error
	calls int
}

func (f *fakeScheduledProbe) ScheduledWork(context.Context) (types.ScheduledWork, error) {
	f.calls++
	return f.work, f.err
}

// attachDeferred consults the probe only while the window is closed, and a
// probe failure leaves the rows untouched instead of failing the request.
func TestAttachDeferredProbesOnlyWhileWindowClosed(t *testing.T) {
	loc := shanghaiLocation(t)
	window := mustExecutionWindow(t, "22:00-04:00", "Asia/Shanghai")
	closedAt := time.Date(2026, 12, 17, 10, 0, 0, 0, loc)
	nextOpen := time.Date(2026, 12, 17, 22, 0, 0, 0, loc)
	var work types.ScheduledWork
	work.AddKnowledge("k", nextOpen)
	probe := &fakeScheduledProbe{work: work}

	h := &KnowledgeHandler{
		windows: staticHandlerWindowSource{cfg: &types.ExecutionWindowConfig{
			Window: window,
			Queues: map[string]struct{}{types.QueueSummary: {}},
		}},
		scheduled: probe,
		now:       func() time.Time { return closedAt },
	}
	rows := []*types.Knowledge{{ID: "k", ParseStatus: types.ParseStatusFinalizing}}
	h.attachDeferred(context.Background(), rows)
	assert.Equal(t, 1, probe.calls)
	require.NotNil(t, rows[0].DeferredUntil)
	assert.Equal(t, nextOpen, *rows[0].DeferredUntil)

	open := []*types.Knowledge{{ID: "k", ParseStatus: types.ParseStatusFinalizing}}
	h.now = func() time.Time { return nextOpen }
	h.attachDeferred(context.Background(), open)
	assert.Equal(t, 1, probe.calls, "the probe is skipped while the window is open")
	assert.Nil(t, open[0].DeferredUntil)

	h.now = func() time.Time { return closedAt }
	probe.err = errors.New("redis down")
	failedRow := &types.Knowledge{ID: "k", ParseStatus: types.ParseStatusFinalizing, StallState: types.StallStateQueued}
	failed := []*types.Knowledge{failedRow}
	h.attachDeferred(context.Background(), failed)
	assert.Nil(t, failed[0].DeferredUntil)
	assert.Equal(t, types.StallStateQueued, failed[0].StallState)
}
