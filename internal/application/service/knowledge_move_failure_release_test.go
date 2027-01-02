package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A move whose retries are exhausted while the document is still claimed in
// the source KB must release the transfer claim. A lingering phase="moving"
// marker used to deadlock the document: delete, reparse and every write were
// rejected with 409 "unfinished move", while a renewed move was refused
// because the document was no longer completed.
func TestMoveTerminalFailureReleasesSourceClaim(t *testing.T) {
	f := transferFixture(t, access.KBTransferMove)
	fault := &transferFaultRepo{KnowledgeRepository: f.repo, failID: "doc"}
	f.svc.repo = fault

	require.ErrorContains(t,
		f.svc.ProcessKnowledgeMove(context.Background(), moveTask(t, []string{"doc"}, "reuse_vectors")),
		"temporary tag cleanup failure")

	row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.Equal(t, "kb", row.KnowledgeBaseID, "a failed move must leave the document in the source KB")
	require.Equal(t, types.ParseStatusFailed, row.ParseStatus)
	require.NotEmpty(t, row.ErrorMessage)
	state, err := transferState(row)
	require.NoError(t, err)
	require.Nil(t, state, "terminal move failure must release the transfer claim")
	require.NoError(t, access.RejectMovingKnowledge(row), "released document must be writable again")
	require.ErrorContains(t,
		validateMoveItem(f.ctx, row, f.kbs.values["kb"], f.kbs.values["other"], "reuse_vectors"),
		"must be completed in the source knowledge base",
		"a renewed move must be refused by the ordinary completed-status rule, not by a stale claim")
	var tenant types.Tenant
	require.NoError(t, f.db.First(&tenant, 7).Error)
	assert.Equal(t, int64(5), tenant.StorageUsed, "release must not change storage accounting")
}

// Documents stuck by an older release (phase="moving" left behind by a move
// that already failed) must reparse cleanly: the stale claim is released
// before the new parse attempt opens, so the processing worker never sees a
// phase="moving" marker and parse completion cannot preserve it.
func TestReparseReleasesStaleMoveClaim(t *testing.T) {
	h := newReparseHarness(t, types.ParseStatusFailed)
	require.NoError(t, setTransferState(&h.repo.row, knowledgeTransferState{
		TaskID:    "dead-move-task",
		Operation: access.KBTransferMove,
		SourceKB:  "kb-1",
		TargetKB:  "other-kb",
		SourceID:  h.original.ID,
		Mode:      "reparse",
		Phase:     "moving",
	}))

	_, err := h.svc.ReparseKnowledge(h.ctx, h.original.ID, nil)

	require.NoError(t, err)
	assert.Equal(t, []string{"open-attempt", "scrub:" + WikiOpIngest + ":knowledge-1", "enqueue"}, h.events)
	row := h.repo.row
	require.Equal(t, types.ParseStatusPending, row.ParseStatus)
	state, err := transferState(&row)
	require.NoError(t, err)
	require.Nil(t, state, "stale move claim must be released before the new parse attempt")
	require.NoError(t, access.RejectMovingKnowledge(&row))
	metadata, err := row.Metadata.Map()
	require.NoError(t, err)
	require.Equal(t, "notes/a.md", metadata["external_id"], "unrelated metadata must survive the release")
}
