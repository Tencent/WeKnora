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
		{ID: "completed", ParseStatus: types.ParseStatusCompleted},
		{ID: "cancelled", ParseStatus: types.ParseStatusCancelled},
		nil,
	}
	scheduled := map[string]time.Time{
		"deferred":            nextOpen,
		"processing-deferred": nextOpen,
		"other-time":          nextOpen.Add(-time.Hour),
		"completed":           nextOpen,
		"cancelled":           nextOpen,
	}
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
	assert.Nil(t, rows[4].DeferredUntil, "terminal rows are never reported as waiting")
	assert.Nil(t, rows[5].DeferredUntil)
	assert.Equal(t, types.StallStateQueued, rows[2].StallState, "unrelated rows keep their verdict")
}

func TestMarkDeferredWindowWorkLeavesOpenAndDisabledWindowsAlone(t *testing.T) {
	loc := shanghaiLocation(t)
	window := mustExecutionWindow(t, "22:00-04:00", "Asia/Shanghai")
	nextOpen := time.Date(2026, 12, 17, 22, 0, 0, 0, loc)
	newRow := func() *types.Knowledge {
		return &types.Knowledge{ID: "k", ParseStatus: types.ParseStatusFinalizing, StallState: types.StallStateQueued}
	}

	open := []*types.Knowledge{newRow()}
	markDeferredWindowWork(open, window, map[string]time.Time{"k": nextOpen}, time.Date(2026, 12, 17, 23, 0, 0, 0, loc))
	assert.Nil(t, open[0].DeferredUntil)
	assert.Equal(t, types.StallStateQueued, open[0].StallState)

	disabled := []*types.Knowledge{newRow()}
	markDeferredWindowWork(disabled, &types.ExecutionWindow{}, map[string]time.Time{"k": nextOpen}, time.Date(2026, 12, 17, 10, 0, 0, 0, loc))
	assert.Nil(t, disabled[0].DeferredUntil)

	noWindow := []*types.Knowledge{newRow()}
	markDeferredWindowWork(noWindow, nil, map[string]time.Time{"k": nextOpen}, time.Date(2026, 12, 17, 10, 0, 0, 0, loc))
	assert.Nil(t, noWindow[0].DeferredUntil)
}

type fakeScheduledProbe struct {
	work  map[string]time.Time
	err   error
	calls int
}

func (f *fakeScheduledProbe) ScheduledWork(context.Context) (map[string]time.Time, error) {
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
	probe := &fakeScheduledProbe{work: map[string]time.Time{"k": nextOpen}}

	h := &KnowledgeHandler{
		window:    window,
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
	failed := []*types.Knowledge{{ID: "k", ParseStatus: types.ParseStatusFinalizing, StallState: types.StallStateQueued}}
	h.attachDeferred(context.Background(), failed)
	assert.Nil(t, failed[0].DeferredUntil)
	assert.Equal(t, types.StallStateQueued, failed[0].StallState)
}
