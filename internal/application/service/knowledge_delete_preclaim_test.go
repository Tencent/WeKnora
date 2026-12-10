package service

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// A pre-claimed row still owns whatever the enrichment fan-out queued before
// the claim landed, so the claim must sweep the queue. Excluding 'deleting'
// here would keep every one of those subtasks alive, which is exactly the
// orphan backlog the sweep exists to remove.
func TestPreclaimedRowStillSweepsQueuedParseTasks(t *testing.T) {
	require.True(t, shouldDequeueParseTasks(types.ParseStatusDeleting),
		"a row pre-claimed by the request path still owns queued subtasks")

	for _, status := range []string{
		types.ParseStatusPending, types.ParseStatusProcessing, types.ParseStatusFinalizing,
	} {
		require.True(t, shouldDequeueParseTasks(status), status)
	}

	// Terminal states own nothing, so the sweep must stay off for them; an
	// unconditional sweep would turn every delete into a queue walk.
	for _, status := range []string{
		types.ParseStatusCompleted, types.ParseStatusFailed, types.ParseStatusCancelled,
	} {
		require.False(t, shouldDequeueParseTasks(status), status)
	}
}

// The claim has to happen on the request path, not when the delete worker runs:
// the worker waits behind the whole low priority backlog, and until it runs the
// row still reads 'processing', so enrichment keeps fanning out subtasks.
func TestPreclaimKnowledgeDeletionClaimsRowAndStopsRunningTasks(t *testing.T) {
	f := newDocumentWriteFixture(t)
	inspector := &cancelPathInspector{}
	f.svc.taskInspector = inspector

	snapshot, err := f.repo.GetKnowledgeByIDOnly(f.ctx, "doc")
	require.NoError(t, err)

	f.svc.PreclaimKnowledgeDeletion(f.ctx, []*types.Knowledge{snapshot})

	current, err := f.repo.GetKnowledgeByIDOnly(f.ctx, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusDeleting, current.ParseStatus,
		"the request path must claim the row so enrichment stops fanning out")
	require.Equal(t, deleteClaimMessage, current.ErrorMessage)
	require.Equal(t, 1, inspector.activeSetSignals,
		"running workers must be signalled on the request path")
	require.Equal(t, []int{1}, inspector.activeSetSizes)
	require.Zero(t, inspector.setSweeps,
		"the request path must not walk the queues: that is what timed the cancel API out")
}

// A stale snapshot must never overwrite what the row has become. The delete
// worker re-reads and classifies instead, so the preclaim stays a no-op there —
// but the user still asked for the document to go, so its running tasks stop
// regardless.
func TestPreclaimKnowledgeDeletionLeavesMovedOnRowToTheWorker(t *testing.T) {
	f := newDocumentWriteFixture(t)
	inspector := &cancelPathInspector{}
	f.svc.taskInspector = inspector

	stale := &types.Knowledge{
		ID:              "doc",
		TenantID:        7,
		KnowledgeBaseID: "kb",
		ParseStatus:     types.ParseStatusProcessing,
	}
	f.svc.PreclaimKnowledgeDeletion(f.ctx, []*types.Knowledge{stale})

	current, err := f.repo.GetKnowledgeByIDOnly(f.ctx, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ManualKnowledgeStatusDraft, current.ParseStatus,
		"a stale snapshot must not overwrite whatever the row has become")
	require.Equal(t, 1, inspector.activeSetSignals,
		"the user asked for the row to go away, so its running tasks still stop")
}

// A backend without the active-cancel capability (Lite mode, light doubles)
// must not panic or skip the claim: the claim is the part that stops fan-out.
func TestPreclaimKnowledgeDeletionClaimsWithoutTaskInspector(t *testing.T) {
	f := newDocumentWriteFixture(t)

	snapshot, err := f.repo.GetKnowledgeByIDOnly(f.ctx, "doc")
	require.NoError(t, err)

	f.svc.PreclaimKnowledgeDeletion(f.ctx, []*types.Knowledge{snapshot})

	current, err := f.repo.GetKnowledgeByIDOnly(f.ctx, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusDeleting, current.ParseStatus)
}

// claimCountingKnowledgeRepo counts the claim statements a batch delete issues.
// One statement per (knowledge base, snapshot status) group is the point: a
// per-row claim would issue one per document, which is what made a
// knowledge-base-wide delete scale with its size.
type claimCountingKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	claims   int
	statuses []string
	rowCount []int
}

// ClaimKnowledgeForDeletion records the statement and forwards it to the real
// repository, so the assertions cover both the count and the effect.
func (r *claimCountingKnowledgeRepo) ClaimKnowledgeForDeletion(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	expectedStatus string,
	ids []string,
	errMsg string,
) (int64, error) {
	r.claims++
	r.statuses = append(r.statuses, expectedStatus)
	r.rowCount = append(r.rowCount, len(ids))
	return r.KnowledgeRepository.ClaimKnowledgeForDeletion(ctx, tenantID, kbID, expectedStatus, ids, errMsg)
}

// Documents sharing a knowledge base and parse status must be claimed in one
// statement. The behaviour is identical to the per-row form, but the request
// path stops scaling with the number of documents.
func TestPreclaimClaimsOneStatementPerStatusGroup(t *testing.T) {
	f := newDocumentWriteFixture(t)
	counting := &claimCountingKnowledgeRepo{KnowledgeRepository: f.svc.repo}
	f.svc.repo = counting

	bulkIDs := []string{"bulk-a", "bulk-b", "bulk-c"}
	for _, id := range bulkIDs {
		require.NoError(t, f.db.Create(&types.Knowledge{
			ID:              id,
			TenantID:        7,
			KnowledgeBaseID: "bulk",
			Title:           id,
			ParseStatus:     types.ParseStatusProcessing,
		}).Error)
	}
	snapshots := make([]*types.Knowledge, 0, len(bulkIDs))
	for _, id := range bulkIDs {
		snapshot, err := counting.GetKnowledgeByIDOnly(f.ctx, id)
		require.NoError(t, err)
		snapshots = append(snapshots, snapshot)
	}

	f.svc.PreclaimKnowledgeDeletion(f.ctx, snapshots)

	require.Equal(t, 1, counting.claims,
		"one status group must cost one statement, not one per document")
	require.Equal(t, []string{types.ParseStatusProcessing}, counting.statuses)
	require.Equal(t, []int{3}, counting.rowCount)
	for _, id := range bulkIDs {
		current, err := counting.GetKnowledgeByIDOnly(f.ctx, id)
		require.NoError(t, err)
		require.Equal(t, types.ParseStatusDeleting, current.ParseStatus)
	}
}

// A row another delete already soft-deleted must not be rewritten into
// 'deleting': it keeps its parse status, so a claim that matched on status alone
// would hand the housekeeping sweep a zombie it did not create.
func TestPreclaimDoesNotClaimSoftDeletedRows(t *testing.T) {
	f := newDocumentWriteFixture(t)
	require.NoError(t, f.db.Create(&types.Knowledge{
		ID:              "gone-doc",
		TenantID:        7,
		KnowledgeBaseID: "bulk",
		Title:           "gone-doc",
		ParseStatus:     types.ParseStatusProcessing,
	}).Error)
	require.NoError(t, f.db.Where("id = ?", "gone-doc").Delete(&types.Knowledge{}).Error)

	f.svc.PreclaimKnowledgeDeletion(f.ctx, []*types.Knowledge{{
		ID:              "gone-doc",
		TenantID:        7,
		KnowledgeBaseID: "bulk",
		ParseStatus:     types.ParseStatusProcessing,
	}})

	var stored types.Knowledge
	require.NoError(t, f.db.Unscoped().Where("id = ?", "gone-doc").First(&stored).Error)
	require.Equal(t, types.ParseStatusProcessing, stored.ParseStatus,
		"a soft-deleted row must keep its parse status")
	require.NotNil(t, stored.DeletedAt)
}

// A batch must signal running workers in one set pass. Walking the set through
// the per-document call would rescan every queue once per document, which is the
// cost this batch form exists to remove.
func TestPreclaimSignalsActiveWorkersInOneSetPass(t *testing.T) {
	f := newDocumentWriteFixture(t)
	inspector := &cancelPathInspector{}
	f.svc.taskInspector = inspector

	snapshots := make([]*types.Knowledge, 0, 2)
	for _, id := range []string{"doc", "other-doc"} {
		snapshot, err := f.repo.GetKnowledgeByIDOnly(f.ctx, id)
		require.NoError(t, err)
		snapshots = append(snapshots, snapshot)
	}

	f.svc.PreclaimKnowledgeDeletion(f.ctx, snapshots)

	require.Equal(t, 1, inspector.activeSetSignals, "the set must be signalled in one pass")
	require.Equal(t, []int{2}, inspector.activeSetSizes)
	require.Zero(t, inspector.activeSignals,
		"the per-document walk must not run when the backend answers for a set")
	require.Zero(t, inspector.setSweeps,
		"the request path must not walk the queues, only the active set")
}

// One document takes the set path too. Branching on the size made a backend that
// implements only the set capability silently skip the signal for a single-doc
// delete, while working for two, and the queue walk costs the same either way.
func TestPreclaimSignalsSingleDocumentThroughTheSetCapability(t *testing.T) {
	f := newDocumentWriteFixture(t)
	inspector := &cancelPathInspector{}
	f.svc.taskInspector = inspector

	snapshot, err := f.repo.GetKnowledgeByIDOnly(f.ctx, "doc")
	require.NoError(t, err)
	f.svc.PreclaimKnowledgeDeletion(f.ctx, []*types.Knowledge{snapshot})

	require.Equal(t, 1, inspector.activeSetSignals, "a single document must use the set capability")
	require.Equal(t, []int{1}, inspector.activeSetSizes)
	require.Empty(t, inspector.activeKnowledgeIDs,
		"the set capability was available, so the per-document call must not run")
}

// The client hangs up on exactly the deletes that take longest, so the claim
// must not inherit the request's cancellation: an aborted context would fail
// every write and leave the rows to the worker, which is the delay the preclaim
// exists to remove.
func TestPreclaimCompletesAfterTheRequestIsCancelled(t *testing.T) {
	f := newDocumentWriteFixture(t)

	snapshot, err := f.repo.GetKnowledgeByIDOnly(f.ctx, "doc")
	require.NoError(t, err)

	cancelled, cancel := context.WithCancel(f.ctx)
	cancel()
	f.svc.PreclaimKnowledgeDeletion(cancelled, []*types.Knowledge{snapshot})

	current, err := f.repo.GetKnowledgeByIDOnly(f.ctx, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusDeleting, current.ParseStatus,
		"a detached claim must still land once the request context is gone")
}

// A backend that only answers the singular capability must keep working: the
// batch falls back to the per-document call, which is slower but correct.
func TestPreclaimFallsBackWhenTheBackendCannotAnswerForASet(t *testing.T) {
	f := newDocumentWriteFixture(t)
	inspector := &singularOnlyInspector{}
	f.svc.taskInspector = inspector

	snapshots := make([]*types.Knowledge, 0, 2)
	for _, id := range []string{"doc", "other-doc"} {
		snapshot, err := f.repo.GetKnowledgeByIDOnly(f.ctx, id)
		require.NoError(t, err)
		snapshots = append(snapshots, snapshot)
	}

	f.svc.PreclaimKnowledgeDeletion(f.ctx, snapshots)

	require.Len(t, inspector.signalled, 2,
		"without the set capability every document is signalled individually")
	require.ElementsMatch(t, []string{"doc", "other-doc"}, inspector.signalled)
}

// singularOnlyInspector answers the per-document active cancel and nothing else,
// standing in for a backend that cannot inspect a whole document set at once.
type singularOnlyInspector struct {
	interfaces.TaskInspector
	signalled []string
}

// CancelActiveTasksForKnowledge records the document it was asked to stop.
func (i *singularOnlyInspector) CancelActiveTasksForKnowledge(
	_ context.Context, knowledgeID string,
) (int, error) {
	i.signalled = append(i.signalled, knowledgeID)
	return 1, nil
}

// Every id rides in the claim statement as a bind parameter, and both drivers cap
// how many a statement may carry. A knowledge base above the cap used to fail the
// whole statement, which quietly turned the preclaim back into worker-only work -
// the exact cost this path exists to remove.
func TestPreclaimChunksLargeClaimIntoBoundedStatements(t *testing.T) {
	f := newDocumentWriteFixture(t)
	counting := &claimCountingKnowledgeRepo{KnowledgeRepository: f.svc.repo}
	f.svc.repo = counting

	const total = 1005
	rows := make([]*types.Knowledge, 0, total)
	snapshots := make([]*types.Knowledge, 0, total)
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("chunk-doc-%04d", i)
		knowledge := &types.Knowledge{
			ID:              id,
			TenantID:        7,
			KnowledgeBaseID: "chunk-kb",
			Title:           id,
			ParseStatus:     types.ParseStatusProcessing,
		}
		rows = append(rows, knowledge)
		snapshots = append(snapshots, knowledge)
	}
	require.NoError(t, f.db.CreateInBatches(rows, 500).Error)

	f.svc.PreclaimKnowledgeDeletion(f.ctx, snapshots)

	require.Equal(t,
		[]int{preclaimClaimChunkSize, total - preclaimClaimChunkSize},
		counting.rowCount,
		"one statement per chunk, so no statement exceeds the driver parameter limit")
}

// A row the claim could not take is handed to the delete worker, which is the
// slow path this optimisation exists to avoid. It must therefore be visible: a
// bare count in an info line left an operator unable to tell which row moved on
// or why the delete fell back.
func TestPreclaimWarnsWithSampleWhenTheClaimFallsShort(t *testing.T) {
	f := newDocumentWriteFixture(t)
	var logs bytes.Buffer
	logger.SetOutput(&logs)
	t.Cleanup(func() { logger.SetOutput(os.Stdout) })

	snapshots := make([]*types.Knowledge, 0, 2)
	for _, id := range []string{"doc", "other-doc"} {
		snapshot, err := f.repo.GetKnowledgeByIDOnly(f.ctx, id)
		require.NoError(t, err)
		snapshots = append(snapshots, snapshot)
	}
	// Soft deleted between the snapshot and the claim: the claim matches live
	// rows only, so it comes up one short.
	require.NoError(t, f.db.Delete(&types.Knowledge{}, "id = ?", "other-doc").Error)

	f.svc.PreclaimKnowledgeDeletion(f.ctx, snapshots)

	require.Contains(t, logs.String(), "left to the delete worker")
	require.Contains(t, logs.String(), "other-doc",
		"the warning must name a sample of the rows it could not claim")
}
