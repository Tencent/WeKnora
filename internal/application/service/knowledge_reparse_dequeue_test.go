package service

import (
	"context"
	"errors"
	"net/http"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// reparseScrubPendingRepo records the wiki pending-op scrub in the shared
// event log so a test can see where it falls relative to dequeue and
// OpenAttempt.
type reparseScrubPendingRepo struct {
	interfaces.TaskPendingOpsRepository
	events *[]string
}

func (r *reparseScrubPendingRepo) DeleteByDedupKey(_ context.Context, _, _, _, dedupKey, op string) error {
	*r.events = append(*r.events, "scrub:"+op+":"+dedupKey)
	return nil
}

type failingCleanupChunkRepo struct {
	replaceFileChunks
	err     error
	deletes *int // counts delete calls when set
}

func (r failingCleanupChunkRepo) DeleteChunksByKnowledgeID(context.Context, uint64, string) error {
	if r.deletes != nil {
		*r.deletes++
	}
	return r.err
}

// newReparseHarness reuses the replace-file harness (single-row repo, event
// log, recording inspector and enqueuer) with a tracker and a wiki pending
// repo that write into the same event log.
func newReparseHarness(t *testing.T, status string) *replaceFileHarness {
	t.Helper()
	h := newReplaceFileHarness(t)
	h.repo.row.ParseStatus = status
	tracker := newAttemptTracker()
	tracker.events = &h.events
	h.svc.spanTracker = tracker
	h.svc.taskPendingRepo = &reparseScrubPendingRepo{events: &h.events}
	return h
}

// A rejected reparse must leave the previous run alone: opening a newer
// attempt made that run's subtasks drop themselves as superseded without
// draining, stranding the row in "finalizing".
func TestReparseKnowledgeRejectedLeavesPreviousRunUntouched(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(h *replaceFileHarness)
		overrides *types.KnowledgeProcessOverrides
		wantErr   string
		// deletes, when set, counts chunk deletes; the test checks it stays 0.
		deletes *int
	}{
		{
			name: "override validation fails",
			setup: func(h *replaceFileHarness) {
				// An image needs a VLM model, which the KB does not have.
				h.repo.row.FileName = "a.png"
				h.repo.row.FileType = "png"
			},
			overrides: &types.KnowledgeProcessOverrides{},
			wantErr:   "VLM",
		},
		{
			// A pdf needs the docreader service, which this service does not
			// have. Cleanup would fail with "database unavailable" if it ran.
			name: "parser engine unavailable",
			setup: func(h *replaceFileHarness) {
				h.repo.row.FileName = "a.pdf"
				h.repo.row.FileType = "pdf"
			},
			wantErr: "is not available",
			deletes: new(int),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newReparseHarness(t, types.ParseStatusFinalizing)
			test.setup(h)
			if test.deletes != nil {
				h.svc.chunkRepo = failingCleanupChunkRepo{
					err:     errors.New("database unavailable"),
					deletes: test.deletes,
				}
			}

			_, err := h.svc.ReparseKnowledge(h.ctx, h.original.ID, test.overrides)

			require.ErrorContains(t, err, test.wantErr)
			assert.Empty(t, h.events, "no dequeue, no new attempt, no wiki scrub")
			assert.Zero(t, h.svc.spanTracker.(*attemptTracker).opened)
			assert.Equal(t, types.ParseStatusFinalizing, h.repo.row.ParseStatus)
			assert.Empty(t, h.tasks.payloads)
			if test.deletes != nil {
				assert.Zero(t, *test.deletes, "the existing chunks must not be deleted")
			}
		})
	}
}

// A reparse over a run that may still own queued tasks drops them before it
// announces the new attempt; a finished run has nothing to drop.
func TestReparseKnowledgeDequeuesOnlyInFlightRuns(t *testing.T) {
	scrub := "scrub:" + WikiOpIngest + ":knowledge-1"
	tests := []struct {
		status string
		want   []string
	}{
		{types.ParseStatusPending, []string{"dequeue:knowledge-1", "open-attempt", scrub, "enqueue"}},
		{types.ParseStatusProcessing, []string{"dequeue:knowledge-1", "open-attempt", scrub, "enqueue"}},
		{types.ParseStatusFinalizing, []string{"dequeue:knowledge-1", "open-attempt", scrub, "enqueue"}},
		{types.ParseStatusCompleted, []string{"open-attempt", scrub, "enqueue"}},
		{types.ParseStatusFailed, []string{"open-attempt", scrub, "enqueue"}},
	}
	for _, test := range tests {
		t.Run(test.status, func(t *testing.T) {
			h := newReparseHarness(t, test.status)

			_, err := h.svc.ReparseKnowledge(h.ctx, h.original.ID, nil)

			require.NoError(t, err)
			assert.Equal(t, test.want, h.events)
			require.Len(t, h.tasks.payloads, 1)
			assert.Equal(t, 1, h.tasks.payloads[0].Attempt, "the task carries the attempt opened for it")
			assert.Equal(t, types.ParseStatusPending, h.repo.row.ParseStatus)
		})
	}
}

// ReplaceKnowledgeFile already dropped the queued tasks before swapping the
// file, so its reparse must not scan the queues a second time.
func TestReplaceKnowledgeFileDequeuesInFlightParseOnce(t *testing.T) {
	h := newReparseHarness(t, types.ParseStatusProcessing)

	_, err := h.replace(t, "# new body", "notes/a.md", nil)

	require.NoError(t, err)
	dequeues := 0
	for _, event := range h.events {
		if event == "dequeue:knowledge-1" {
			dequeues++
		}
	}
	assert.Equal(t, 1, dequeues)
}

// An ingest op left by an earlier wiki-enabled run would drain a slot of the
// new attempt, so the scrub runs even when the KB has wiki turned off now.
func TestReparseKnowledgeScrubsWikiOpWhenWikiDisabled(t *testing.T) {
	h := newReparseHarness(t, types.ParseStatusCompleted)
	kb, err := h.svc.kbService.GetKnowledgeBaseByID(h.ctx, "kb-1")
	require.NoError(t, err)
	require.False(t, kb.IsWikiEnabled())

	_, err = h.svc.ReparseKnowledge(h.ctx, h.original.ID, nil)

	require.NoError(t, err)
	assert.Contains(t, h.events, "scrub:"+WikiOpIngest+":knowledge-1")
}

// A document a delete already owns must not be given index work. Its status
// write is refused by the repository guard, so the reparse would report success
// while changing nothing; the caller has to hear about it instead.
func TestReparseKnowledgeRejectsADocumentBeingDeleted(t *testing.T) {
	h := newReparseHarness(t, types.ParseStatusDeleting)

	_, err := h.svc.ReparseKnowledge(h.ctx, h.original.ID, nil)

	require.ErrorContains(t, err, "being deleted")
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok, "the handler maps this to a status code, so it must be an AppError")
	require.Equal(t, http.StatusConflict, appErr.HTTPCode)
	assert.Empty(t, h.events, "no dequeue, no new attempt, no wiki scrub")
	assert.Zero(t, h.svc.spanTracker.(*attemptTracker).opened)
	assert.Empty(t, h.tasks.payloads, "no task may be enqueued for a row going away")
	assert.Equal(t, types.ParseStatusDeleting, h.repo.row.ParseStatus)
}

// reparseWriteRefusedRepo is the race the admission check cannot close: the row
// looked available when it was loaded, and a delete claimed it before the status
// write. The repository guard reports that as a skipped write.
type reparseWriteRefusedRepo struct {
	*replaceFileRepo
}

func (r reparseWriteRefusedRepo) UpdateKnowledgeUnlessDeleting(
	context.Context, *types.Knowledge,
) (bool, error) {
	return false, nil
}

// The refusal must reach the caller as a conflict with nothing enqueued, instead
// of a success for work that will never run.
func TestReparseKnowledgeReportsAConflictWhenTheWriteIsSkipped(t *testing.T) {
	h := newReparseHarness(t, types.ParseStatusProcessing)
	h.svc.repo = reparseWriteRefusedRepo{replaceFileRepo: h.repo}

	_, err := h.svc.ReparseKnowledge(h.ctx, h.original.ID, nil)

	require.ErrorContains(t, err, "being deleted")
	appErr, ok := apperrors.IsAppError(err)
	require.True(t, ok)
	require.Equal(t, http.StatusConflict, appErr.HTTPCode)
	assert.Empty(t, h.tasks.payloads, "no task may be enqueued once the write was refused")
}
