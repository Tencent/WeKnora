package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestWikiSelectedClaimRetainsNativeOwnershipAndAbortCleanup(t *testing.T) {
	f := fixture.New(t)
	f.PreparePublished(t)
	ctx := types.WithExecutionTenant(context.Background(), 1)
	repo := repository.NewTaskPendingOpsRepository(f.DB)
	s := &wikiIngestService{pendingRepo: repo}
	var rows []*types.TaskPendingOp
	for _, id := range []string{"selected", "other"} {
		raw, err := json.Marshal(WikiPendingOp{KnowledgeID: id, Op: WikiOpIngest, Attempt: 7})
		require.NoError(t, err)
		row := &types.TaskPendingOp{
			TenantID: 1, TaskType: wikiTaskType, Scope: wikiTaskScope,
			ScopeID: "public-two", DedupKey: id, Op: WikiOpIngest, Payload: raw, FailCount: 2,
		}
		require.NoError(t, repo.Enqueue(ctx, row))
		rows = append(rows, row)
	}
	lifecycle := &wikiClaimLifecycle{}
	parent, cancel := context.WithCancel(context.WithValue(ctx, wikiClaimLifecycleKey{}, lifecycle))
	ops, ids, claims, err := s.claimSelectedWikiWithOwnership(parent, "public-two", "selected")
	require.NoError(t, err)
	require.Len(t, ops, 1)
	require.Equal(t, "selected", ops[0].KnowledgeID)
	require.Equal(t, []int64{rows[0].ID}, ids)
	require.Contains(t, claims, rows[0].ID)
	require.NotContains(t, claims, rows[1].ID)
	// The ordinary shutdown lifecycle can release the selected claim even
	// after cancellation, without clearing progress or changing the failure budget.
	cancel()
	lifecycle.finish()
	for _, row := range rows {
		var stored types.TaskPendingOp
		require.NoError(t, f.DB.First(&stored, row.ID).Error)
		require.Nil(t, stored.ClaimedAt)
		require.Equal(t, row.FailCount, stored.FailCount)
		require.JSONEq(t, string(row.Payload), string(stored.Payload))
	}
}

func TestWikiSelectedFollowUpsReturnToKnowledgeBaseScope(t *testing.T) {
	for name, schedule := range map[string]func(*wikiIngestService, context.Context, WikiIngestPayload){
		"capped":         (*wikiIngestService).scheduleCappedRetry,
		"finalize":       (*wikiIngestService).scheduleFinalize,
		"finalize-retry": (*wikiIngestService).scheduleFinalizeRetry,
		"stale": func(s *wikiIngestService, c context.Context, p WikiIngestPayload) {
			s.scheduleStaleClaimRecheck(c, p)
		},
		"follow-up": func(s *wikiIngestService, c context.Context, p WikiIngestPayload) {
			s.scheduleFollowUp(c, p, wikiFollowUpDelay, 10, 1, false)
		},
		"follow-up-recheck": func(s *wikiIngestService, c context.Context, p WikiIngestPayload) {
			s.scheduleFollowUpRecheck(c, p)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, queue := newFollowUpTestService(t, 3)
			payload := WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb", KnowledgeID: "selected"}
			schedule(s, context.Background(), payload)
			require.NotEmpty(t, queue.tasks)
			for _, task := range queue.tasks {
				var next WikiIngestPayload
				require.NoError(t, json.Unmarshal(task.Payload(), &next))
				require.Empty(t, next.KnowledgeID)
				require.Equal(t, payload.KnowledgeBaseID, next.KnowledgeBaseID)
			}
			require.Equal(t, "selected", payload.KnowledgeID, "the caller's identity stays immutable")
		})
	}
}

func TestWikiSelectedIdentityIsValidatedBeforeServices(t *testing.T) {
	for _, id := range []string{" padded ", strings.Repeat("x", 65)} {
		raw, err := json.Marshal(WikiIngestPayload{KnowledgeID: id})
		require.NoError(t, err)
		err = (&wikiIngestService{}).ProcessWikiIngest(context.Background(), asynq.NewTask(types.TypeWikiIngest, raw))
		require.Error(t, err)
	}
}
