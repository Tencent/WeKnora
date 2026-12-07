package service

import (
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// Synchronous callers have no queue behind them: when a delete fails, nothing
// will ever rewrite the rows it already claimed. Leaving them in the transient
// deleting state hides the document until housekeeping recovers it over an hour
// later with a generic message, so the real cause is recorded right here.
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

func TestSyncSingleDeleteFailureSettlesClaimedRow(t *testing.T) {
	f := newDocumentWriteFixture(t)
	f.graph.err = errors.New("graph unavailable")

	require.ErrorContains(t, f.svc.DeleteKnowledge(f.ctx, "doc"), "graph unavailable")

	row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusFailed, row.ParseStatus)
	require.Contains(t, row.ErrorMessage, "delete failed: graph unavailable")
}

// Queued deletes keep the row in deleting: asynq still has retries, and the
// dead-letter callback settles it with the real error once those run out.
// Settling early would abort the retry, because the next attempt's claim would
// find a status that is no longer deleting and fail with SkipRetry.
func TestQueuedDeleteFailureLeavesRowForRetry(t *testing.T) {
	f := newDocumentWriteFixture(t)
	f.graph.err = errors.New("graph unavailable")

	require.ErrorContains(t, f.svc.deleteKnowledgeList(f.ctx, []string{"doc"}, false), "graph unavailable")

	row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusDeleting, row.ParseStatus)
	// The claim leaves its own marker; what must not appear is the settlement
	// written for synchronous callers.
	require.NotContains(t, row.ErrorMessage, "delete failed:")
	require.Empty(t, f.tenants.adjustments)
}

// A row that another delete already removed must not be resurrected or charged
// by this delete's failure handling.
func TestSyncDeleteFailureDoesNotTouchRowsOwnedElsewhere(t *testing.T) {
	f := newDocumentWriteFixture(t)
	require.NoError(t, f.db.Where("id = ?", "doc").Delete(&types.Knowledge{}).Error)
	f.graph.err = errors.New("graph unavailable")

	// Planning rejects a missing row before any claim, so the delete is a no-op.
	err := f.svc.DeleteKnowledgeList(f.ctx, []string{"doc"})
	require.Error(t, err)
	require.Zero(t, f.repo.writes)
	require.Empty(t, f.tenants.adjustments)
}
