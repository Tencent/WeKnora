package service

import (
	"context"
	"testing"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// requeueFailedOps is the only writer of document-level dead letters without a
// wiki_ingest_results row. The archived reason must carry the sanitized stop
// reason of the failure that exhausted the budget (mapped by wikiStopReason),
// so the recovery list can show an actionable cause; rows archived without a
// mapped reason keep the bookkeeping text.
func TestWikiRequeueFailedOpsArchivesStopReason(t *testing.T) {
	s, db := newWikiLookupRecoveryService(t, "kb-1", nil)
	require.NoError(t, db.AutoMigrate(&types.TaskDeadLetter{}))
	s.deadLetterRepo = apprepo.NewTaskDeadLetterRepository(db)
	seedWikiLookupTask(t, s, db, "kb-1", "k-1")
	var row types.TaskPendingOp
	require.NoError(t, db.First(&row).Error)

	fail := WikiPendingOp{Op: WikiOpIngest, KnowledgeID: "k-1"}
	fail.dbID = row.ID
	payload := WikiIngestPayload{TenantID: 7, KnowledgeBaseID: "kb-1"}
	// Spend the in-batch budget; the final, archiving pass carries the stop
	// reason of the failure that exhausted it.
	for range wikiMaxFailRetries {
		require.NoError(t, s.requeueFailedOps(context.Background(), payload, []WikiPendingOp{fail}, nil))
	}
	require.NoError(t, s.requeueFailedOps(context.Background(), payload, []WikiPendingOp{fail},
		map[int64]string{row.ID: "Model rate limit persisted after retries"}))
	var letters []types.TaskDeadLetter
	require.NoError(t, db.Find(&letters).Error)
	require.Len(t, letters, 1)
	require.Equal(t, "Model rate limit persisted after retries", letters[0].LastError)
	require.Equal(t, wikiMaxFailRetries+1, letters[0].FailCount)
}

// A failure wikiStopReason cannot map (empty reason) keeps the existing
// bookkeeping text, so legacy behavior is unchanged for unmapped errors.
func TestWikiRequeueFailedOpsKeepsBookkeepingTextWithoutReason(t *testing.T) {
	s, db := newWikiLookupRecoveryService(t, "kb-1", nil)
	require.NoError(t, db.AutoMigrate(&types.TaskDeadLetter{}))
	s.deadLetterRepo = apprepo.NewTaskDeadLetterRepository(db)
	seedWikiLookupTask(t, s, db, "kb-1", "k-1")
	var row types.TaskPendingOp
	require.NoError(t, db.First(&row).Error)

	fail := WikiPendingOp{Op: WikiOpIngest, KnowledgeID: "k-1"}
	fail.dbID = row.ID
	payload := WikiIngestPayload{TenantID: 7, KnowledgeBaseID: "kb-1"}
	for range wikiMaxFailRetries + 1 {
		require.NoError(t, s.requeueFailedOps(context.Background(), payload, []WikiPendingOp{fail}, nil))
	}
	var letters []types.TaskDeadLetter
	require.NoError(t, db.Find(&letters).Error)
	require.Len(t, letters, 1)
	require.Equal(t, "exceeded wikiMaxFailRetries=5 (in-batch retries)", letters[0].LastError)
}
