package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type supersedingSummaryChunkService struct {
	interfaces.ChunkService
	onList func()
}

func (c supersedingSummaryChunkService) ListChunksByKnowledgeID(context.Context, string) ([]*types.Chunk, error) {
	c.onList()
	return nil, nil
}

// The first task passes its initial attempt check. While it reads chunks,
// a new attempt publishes a summary. A delayed empty result from the first
// task must preserve the new summary and its remaining subtask count.
func TestProcessSummaryGenerationPreservesNewerAttemptDuringChunkRead(t *testing.T) {
	h := newReparseE2EHarness(t)
	doc := summaryKnowledge()
	doc.TenantID, doc.KnowledgeBaseID = h.tenant.ID, h.kb.ID
	doc.PendingSubtasksCount = 1
	require.NoError(t, h.db.Create(doc).Error)
	require.NoError(t, h.db.Model(h.kb).UpdateColumn("summary_model_id", "test").Error)

	ctx := context.Background()
	_, first, err := h.svc.spanTracker.OpenAttempt(ctx, doc.ID, "")
	require.NoError(t, err)

	listed := false
	h.svc.chunkService = supersedingSummaryChunkService{onList: func() {
		listed = true
		_, second, err := h.svc.spanTracker.OpenAttempt(ctx, doc.ID, "")
		require.NoError(t, err)
		require.Greater(t, second, first)
		require.NoError(t, h.db.Model(doc).Updates(map[string]any{
			"description": "新一轮摘要", "summary_status": types.SummaryStatusCompleted,
			"parse_status": types.ParseStatusFinalizing, "pending_subtasks_count": 2,
		}).Error)
	}}

	wire, err := json.Marshal(types.SummaryGenerationPayload{
		TenantID: doc.TenantID, KnowledgeID: doc.ID, KnowledgeBaseID: h.kb.ID, Attempt: first,
	})
	require.NoError(t, err)
	require.NoError(t, h.svc.ProcessSummaryGeneration(ctx, asynq.NewTask(types.TypeSummaryGeneration, wire)))
	require.True(t, listed)

	got, err := h.svc.repo.GetKnowledgeByID(ctx, doc.TenantID, doc.ID)
	require.NoError(t, err)
	require.Equal(t, 2, got.PendingSubtasksCount)
	require.Equal(t, "新一轮摘要", got.Description)
	require.Equal(t, types.SummaryStatusCompleted, got.SummaryStatus)
}
