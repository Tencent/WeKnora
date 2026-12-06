// Adapted from upstream #4357 f5cfa0ff5; existing tracker and runner metadata are reused.
package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpanTracker_FailSpanRetryable_KeepsRootOpenWhileRetriesRemain(t *testing.T) {
	ctx := context.Background()
	// Every main pipeline stage goes through the same deferral, not just the
	// docreader one a report happens to show.
	for _, stage := range types.AllStages {
		t.Run(stage, func(t *testing.T) {
			tracker, db := setupSpanTrackerTest(t)
			kid := "kid-retry-" + stage
			_, attempt, err := tracker.OpenAttempt(ctx, kid, "")
			require.NoError(t, err)

			// The first run fails in a main stage. asynq retries reuse the
			// payload, so the next run records onto this same attempt and may
			// still complete it.
			first := types.WithTaskRetryMetadata(ctx, 0, 3)
			span := tracker.BeginStage(first, kid, attempt, stage, nil)
			tracker.FailSpanRetryable(first, span, "STAGE_FAILED", "transient upstream", errors.New("boom"))

			status, code, _ := rootSpan(t, db, kid, attempt)
			assert.Equal(t, types.SpanStatusRunning, status, "root stays open while a retry is left")
			assert.Empty(t, code, "an attempt that can still succeed must not be attributed a failure")

			// The retry succeeds. Before this fix the root was already terminal
			// here, so FinalizeAttempt returned on its guard and the UI showed
			// a red error banner above an all-done trace.
			tracker.FinalizeAttempt(types.WithTaskRetryMetadata(ctx, 1, 3),
				kid, attempt, types.SpanStatusDone, nil, "", "")
			status, code, message := rootSpan(t, db, kid, attempt)
			assert.Equal(t, types.SpanStatusDone, status)
			assert.Empty(t, code, "no stale error code survives a successful retry")
			assert.Empty(t, message)

			// A failure arriving after the attempt closed must not reopen it.
			late := tracker.BeginStage(first, kid, attempt, stage, nil)
			tracker.FailSpanRetryable(types.WithTaskRetryMetadata(ctx, 3, 3),
				late, "STAGE_FAILED", "later failure", errors.New("boom"))
			status, _, _ = rootSpan(t, db, kid, attempt)
			assert.Equal(t, types.SpanStatusDone, status, "a terminal attempt stays terminal")
		})
	}
}

func TestSpanTracker_FailSpanRetryable_ClosesRootOnTheLastRetry(t *testing.T) {
	tracker, db := setupSpanTrackerTest(t)
	ctx := context.Background()

	_, attempt, err := tracker.OpenAttempt(ctx, "kid-final", "")
	require.NoError(t, err)
	last := types.WithTaskRetryMetadata(ctx, 3, 3)
	docreader := tracker.BeginStage(last, "kid-final", attempt, types.StageDocReader, nil)
	tracker.FailSpanRetryable(last, docreader,
		"DOCREADER_PARSE_FAILED", "engine core initialization failed", errors.New("boom"))
	status, code, message := rootSpan(t, db, "kid-final", attempt)
	assert.Equal(t, types.SpanStatusFailed, status, "exhausted retries must not hang at 进行中")
	assert.Equal(t, "DOCREADER_PARSE_FAILED", code)
	assert.Equal(t, "engine core initialization failed", message)

	// With no task runner in the context at all — a synchronous reparse, or a
	// caller outside asynq — the failure is final, as it was before.
	_, syncAttempt, err := tracker.OpenAttempt(ctx, "kid-sync", "")
	require.NoError(t, err)
	post := tracker.BeginStage(ctx, "kid-sync", syncAttempt, types.StagePostProcess, nil)
	tracker.FailSpanRetryable(ctx, post, "POSTPROCESS_FAILED", "no retry metadata", errors.New("boom"))
	status, _, _ = rootSpan(t, db, "kid-sync", syncAttempt)
	assert.Equal(t, types.SpanStatusFailed, status)
}

// Unused queue budget does not make an acknowledged failure retryable.
func TestSpanTracker_FailSpan_ClosesRootWithUnusedRetries(t *testing.T) {
	for _, stage := range types.AllStages {
		t.Run(stage, func(t *testing.T) {
			tracker, db := setupSpanTrackerTest(t)
			ctx := types.WithTaskRetryMetadata(context.Background(), 0, 3)
			_, attempt, err := tracker.OpenAttempt(ctx, "terminal", "")
			require.NoError(t, err)
			span := tracker.BeginStage(ctx, "terminal", attempt, stage, nil)
			tracker.FailSpan(ctx, span, "PERMANENT_FAILURE", "cannot continue", nil)
			status, code, message := rootSpan(t, db, "terminal", attempt)
			require.Equal(t, types.SpanStatusFailed, status)
			require.Equal(t, "PERMANENT_FAILURE", code)
			require.Equal(t, "cannot continue", message)
		})
	}
}
