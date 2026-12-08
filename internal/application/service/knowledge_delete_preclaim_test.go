package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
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
	require.Equal(t, []string{"doc"}, inspector.activeKnowledgeIDs,
		"running workers must be signalled on the request path")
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
	require.Equal(t, []string{"doc"}, inspector.activeKnowledgeIDs,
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
