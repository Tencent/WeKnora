package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// The settle write must survive the very context that caused the failure. An
// asynq task that ran out of its Timeout, or a client that hung up, leaves the
// delete's own context cancelled; writing the failure through it would fail and
// strand the row in deleting — the zombie this whole path exists to prevent.
func TestFailedDeleteSettlesEvenWhenItsContextIsCancelled(t *testing.T) {
	f := newDocumentWriteFixture(t)
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").
		Update("parse_status", types.ParseStatusDeleting).Error)

	planCtx, cancel := context.WithCancel(f.ctx)
	plan := &knowledgeDeletePlan{
		ctx:       planCtx,
		ids:       []string{"doc"},
		knowledge: []*types.Knowledge{{ID: "doc", TenantID: 7, KnowledgeBaseID: "kb"}},
	}
	cancel()

	f.svc.settleFailedDelete(f.ctx, plan, errors.New("graph unavailable"))

	row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusFailed, row.ParseStatus,
		"settling on the cancelled context would leave the row in deleting")
	require.Contains(t, row.ErrorMessage, "delete failed: graph unavailable")
}

// A failed delete must never leave a claimed row hidden in the transient
// "deleting" state: that state is invisible to normal queries, and nothing
// rewrites it for over an hour, after which housekeeping replaces the real cause
// with a generic "recovered by housekeeping" message.
func TestSyncDeleteFailureSettlesClaimedRows(t *testing.T) {
	f := newDocumentWriteFixture(t)
	f.graph.err = errors.New("graph unavailable")

	err := f.svc.DeleteKnowledgeList(f.ctx, []string{"doc"})
	require.ErrorContains(t, err, "graph unavailable")

	row, getErr := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, getErr)
	require.Equal(t, types.ParseStatusFailed, row.ParseStatus)
	require.Contains(t, row.ErrorMessage, "delete failed: graph unavailable")
	// A failed delete removes nothing, so it must not charge the tenant.
	require.Empty(t, f.tenants.adjustments)
}

// The success path carries the same obligation as the failure paths: a document
// the user deleted must not be left in the invisible 'deleting' state. Here the
// soft delete is the only writer that can settle it — settleFailedDelete reaches
// active rows only, and housekeeping is hours away (its deleting sweep no longer
// sees a removed row at all once the delete settled it).
func TestSuccessfulDeleteSettlesRowOutOfDeleting(t *testing.T) {
	f := newDocumentWriteFixture(t)

	require.NoError(t, f.svc.DeleteKnowledgeList(f.ctx, []string{"doc"}))

	// The row is soft-deleted, so only an unscoped read can see it.
	var row types.Knowledge
	require.NoError(t, f.db.Unscoped().First(&row, "id = ?", "doc").Error)
	require.True(t, row.DeletedAt.Valid, "the delete must have removed the row")
	require.Equal(t, types.ParseStatusFailed, row.ParseStatus,
		"a removed row left in deleting stays invisible until housekeeping rewrites it hours later")
	require.Equal(t, "deleted by user", row.ErrorMessage)
}

func TestSyncSingleDeleteFailureSettlesClaimedRow(t *testing.T) {
	f := newDocumentWriteFixture(t)
	f.graph.err = errors.New("graph unavailable")

	require.ErrorContains(t, f.svc.DeleteKnowledge(f.ctx, "doc"), "graph unavailable")

	row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusFailed, row.ParseStatus)
	require.Contains(t, row.ErrorMessage, "delete failed: graph unavailable")
}

// The queued path settles too. Relying on the dead-letter callback instead would
// lose every terminal failure: that callback returns early on asynq.SkipRetry,
// and housekeeping is an hour away.
//
// Settling does not abort the retry: the next attempt re-reads the row as its
// snapshot (now "failed"), the claim matches whatever status the snapshot
// carries, and the delete completes. The retry half of that contract is covered
// by TestDeleteTaskRetriesAfterPartialCleanupAndAlreadyDeletedRows.
func TestQueuedDeleteFailureSettlesClaimedRows(t *testing.T) {
	f := newDocumentWriteFixture(t)
	task := deleteDocumentTask(t, types.KnowledgeListDeletePayload{
		TenantID: 7, KnowledgeBaseID: "kb", KnowledgeIDs: []string{"doc"},
	})
	f.graph.err = errors.New("graph unavailable")

	require.ErrorContains(t, f.svc.ProcessKnowledgeListDelete(f.ctx, task), "graph unavailable")

	row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusFailed, row.ParseStatus)
	require.Contains(t, row.ErrorMessage, "delete failed: graph unavailable")
	require.Empty(t, f.tenants.adjustments)
}

// A stale snapshot caused by the row moving on is not a reason to give up: the
// row is still there and the user still wants it deleted, so the batch must be
// retried rather than marked terminal. Terminal here would strand every row
// claimed before it, because asynq skips retries for SkipRetry and the
// dead-letter callback skips them as well — so the caller must see a retryable
// error.
func TestDeleteClaimMissOnMovedOnRowIsRetryable(t *testing.T) {
	f := newDocumentWriteFixture(t)
	plan, err := f.svc.planKnowledgeDelete(f.ctx, []string{"doc"})
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").
		Update("parse_status", types.ParseStatusFinalizing).Error)

	err = f.svc.executeKnowledgeDelete(plan, true)
	require.Error(t, err)
	require.NotErrorIs(t, err, asynq.SkipRetry, "a moved-on row must be retried, not abandoned")
	require.Contains(t, err.Error(), "changed to finalizing")

	row, getErr := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, getErr)
	require.Equal(t, types.ParseStatusFinalizing, row.ParseStatus,
		"a claim that missed must not touch the row")
}

// A terminal failure part-way through a batch leaves the rows claimed before it
// behind: no retry will come, and the dead-letter callback does not run for a
// terminal error. Settlement must cover them, must not touch the row that caused
// the terminal error, and must not store the queue's retry sentinel as the
// user-visible reason.
func TestTerminalDeleteFailureSettlesRowsClaimedBeforeIt(t *testing.T) {
	f := newDocumentWriteFixture(t)
	require.NoError(t, f.db.Create(&types.Knowledge{
		ID:              "will-move",
		TenantID:        7,
		KnowledgeBaseID: "kb",
		Title:           "will move",
		Type:            types.KnowledgeTypeManual,
		ParseStatus:     types.ParseStatusCompleted,
	}).Error)

	// Plan while both rows belong here, then move the second one away: its claim
	// now misses on the knowledge base, which is terminal.
	plan, err := f.svc.planKnowledgeDelete(f.ctx, []string{"doc", "will-move"})
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "will-move").
		Update("knowledge_base_id", "other").Error)

	err = f.svc.executeKnowledgeDelete(plan, true)
	require.ErrorIs(t, err, asynq.SkipRetry)

	// This is what every failed delete does, sync or queued.
	f.svc.settleFailedDelete(f.ctx, plan, err)

	row, getErr := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, getErr)
	require.Equal(t, types.ParseStatusFailed, row.ParseStatus,
		"a row claimed before the terminal failure must not be left in 'deleting'")
	require.Contains(t, row.ErrorMessage, "delete failed:")
	require.NotContains(t, row.ErrorMessage, "asynq:",
		"the queue's retry sentinel is not a reason a user should read")

	moved, movedErr := f.repo.GetKnowledgeByID(f.ctx, 7, "will-move")
	require.NoError(t, movedErr)
	require.Equal(t, "other", moved.KnowledgeBaseID)
	require.Equal(t, types.ParseStatusCompleted, moved.ParseStatus,
		"the row that moved away must be left exactly as it is")
}

// The settlement is a compare-and-set: a row another delete already removed is
// no longer active and no longer deleting, so it must be left alone.
func TestSettleFailedDeleteSkipsRowsOwnedElsewhere(t *testing.T) {
	f := newDocumentWriteFixture(t)
	plan, err := f.svc.planKnowledgeDelete(f.ctx, []string{"doc"})
	require.NoError(t, err)
	require.NoError(t, f.db.Where("id = ?", "doc").Delete(&types.Knowledge{}).Error)
	writesBefore := f.repo.writes

	f.svc.settleFailedDelete(f.ctx, plan, errors.New("graph unavailable"))

	require.Equal(t, writesBefore, f.repo.writes, "a removed row must not be updated")
	require.Empty(t, f.tenants.adjustments)
}

// The reason stored for the user must describe the failure, not the queue's
// retry policy.
func TestDeleteFailureReasonDropsQueueSentinels(t *testing.T) {
	require.Equal(t, "graph unavailable",
		deleteFailureReason(errors.New("graph unavailable")))
	wrapped := errors.New("knowledge k moved to another knowledge base: " + asynq.SkipRetry.Error())
	require.Equal(t, "knowledge k moved to another knowledge base", deleteFailureReason(wrapped))
}
