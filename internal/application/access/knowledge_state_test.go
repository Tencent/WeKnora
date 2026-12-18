package access

import (
	"encoding/json"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func knowledgeWithTransferState(
	t *testing.T, phase string, parseStatus string,
) *types.Knowledge {
	t.Helper()
	raw, err := json.Marshal(map[string]string{
		"task_id":   "task-1",
		"operation": string(KBTransferMove),
		"source_kb": "kb",
		"target_kb": "other",
		"source_id": "doc",
		"phase":     phase,
	})
	require.NoError(t, err)
	fields := map[string]json.RawMessage{types.KnowledgeTransferMetadataKey: raw}
	encoded, err := json.Marshal(fields)
	require.NoError(t, err)
	return &types.Knowledge{
		ID:              "doc",
		TenantID:        7,
		KnowledgeBaseID: "kb",
		ParseStatus:     parseStatus,
		Metadata:        encoded,
	}
}

func requireUnfinishedMoveConflict(t *testing.T, err error) {
	t.Helper()
	require.Error(t, err)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, 409, appErr.HTTPCode)
}

// A live move (parse_status still processing) keeps rejecting writes.
func TestRejectMovingKnowledgeBlocksLiveMove(t *testing.T) {
	for _, status := range []string{
		types.ParseStatusProcessing, types.ParseStatusPending, types.ParseStatusCompleted,
	} {
		row := knowledgeWithTransferState(t, "moving", status)
		requireUnfinishedMoveConflict(t, RejectMovingKnowledge(row))
	}
}

// A document whose move terminally failed (parse_status=failed with the
// phase="moving" marker left by an older release or a lost task) must stay
// operable: the move is over and nothing will advance the phase.
func TestRejectMovingKnowledgeReleasesFailedMove(t *testing.T) {
	row := knowledgeWithTransferState(t, "moving", types.ParseStatusFailed)
	require.NoError(t, RejectMovingKnowledge(row))
}

func TestRejectMovingKnowledgeIgnoresOtherStates(t *testing.T) {
	row := knowledgeWithTransferState(t, "reparse_pending", types.ParseStatusFailed)
	require.NoError(t, RejectMovingKnowledge(row))

	row.Metadata = nil
	require.NoError(t, RejectMovingKnowledge(row))

	require.Error(t, RejectMovingKnowledge(nil))

	row = knowledgeWithTransferState(t, "moving", types.ParseStatusFailed)
	row.Metadata = types.JSON(`{broken`)
	require.Error(t, RejectMovingKnowledge(row))
}
