package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// This uses the actual handler and persistent tracker, so the identical fixture
// can demonstrate the old root-failed / document-completed contradiction.
func TestPostprocessRetryCompletionRootContract(t *testing.T) {
	for _, tc := range []struct {
		name string
		ctx  context.Context
		err  error
		want string
	}{
		{
			"remaining retry", types.WithTaskRetryMetadata(context.Background(), 0, 3),
			errors.New("database unavailable"), types.SpanStatusRunning,
		},
		{
			"exhausted", types.WithTaskRetryMetadata(context.Background(), 3, 3),
			errors.New("database unavailable"), types.SpanStatusFailed,
		},
		{"outside runner", context.Background(), errors.New("database unavailable"), types.SpanStatusFailed},
		{
			"skip retry", types.WithTaskRetryMetadata(context.Background(), 0, 3),
			fmt.Errorf("permanent: %w", asynq.SkipRetry), types.SpanStatusFailed,
		},
		{
			"revoked", types.WithTaskRetryMetadata(context.Background(), 0, 3),
			fmt.Errorf("revoked: %w", asynq.RevokeTask), types.SpanStatusFailed,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			knowledge := &types.Knowledge{
				ID: "doc", TenantID: 7, KnowledgeBaseID: "kb", ParseStatus: types.ParseStatusProcessing,
			}
			require.NoError(t, knowledge.SetProcessOverrides(&types.KnowledgeProcessOverrides{
				SummaryEnabled: processConfigBoolPtr(false),
			}))
			repo := &optionalSummaryKnowledgeRepo{
				wikiEnqueueFailureKnowledgeRepo: wikiEnqueueFailureKnowledgeRepo{knowledge: knowledge},
				completionErr:                   tc.err,
			}
			tracker, db := setupSpanTrackerTest(t)
			_, attempt, err := tracker.OpenAttempt(tc.ctx, knowledge.ID, "")
			require.NoError(t, err)
			queue := &wikiEnqueueFailureTaskQueue{}
			svc := &KnowledgePostProcessService{
				knowledgeRepo: repo, spanTracker: tracker, taskEnqueuer: queue,
				kbService: &wikiEnqueueFailureKBService{kb: &types.KnowledgeBase{
					ID: "kb", TenantID: 7,
					Type: types.KnowledgeBaseTypeDocument, AutoTagConfig: &types.AutoTagConfig{Enabled: true},
				}},
				chunkRepo: &wikiEnqueueFailureChunkRepo{chunks: []*types.Chunk{{
					ID: "chunk", TenantID: 7,
					KnowledgeID: "doc", KnowledgeBaseID: "kb", ChunkType: types.ChunkTypeText,
					Content: "row R1 | value 00123 | rate 12.50%",
				}}},
			}
			payload, err := json.Marshal(types.KnowledgePostProcessPayload{
				TenantID: 7, KnowledgeID: "doc", KnowledgeBaseID: "kb", Attempt: attempt,
			})
			require.NoError(t, err)
			task := asynq.NewTask(types.TypeKnowledgePostProcess, payload)
			require.ErrorIs(t, svc.Handle(tc.ctx, task), tc.err)
			status, code, _ := rootSpan(t, db, knowledge.ID, attempt)
			require.Equal(t, tc.want, status)
			require.Equal(t, types.ParseStatusProcessing, knowledge.ParseStatus)
			require.Empty(t, queue.taskTypes, "failed completion must not spawn automatic tagging")
			if tc.want != types.SpanStatusRunning {
				require.Equal(t, "COMPLETION_FAILED", code)
				return
			}
			require.Empty(t, code)
			repo.completionErr = nil
			retry := types.WithTaskRetryMetadata(tc.ctx, 1, 3)
			require.NoError(t, svc.Handle(retry, task))
			status, code, message := rootSpan(t, db, knowledge.ID, attempt)
			require.Equal(t, types.SpanStatusDone, status)
			require.Empty(t, code)
			require.Empty(t, message)
			require.Equal(t, types.ParseStatusCompleted, knowledge.ParseStatus)
			require.Equal(t, []string{types.TypeKnowledgeAutoTag}, queue.taskTypes)
			require.NoError(t, svc.Handle(retry, task))
			require.Equal(t, []string{types.TypeKnowledgeAutoTag}, queue.taskTypes,
				"duplicate completed delivery must not re-enqueue enrichment")
		})
	}
}

func TestPostprocessRetryWikiTriggerRootContract(t *testing.T) {
	const id = "wiki-retry-root"
	pending := &wikiEnqueueFailurePendingRepo{}
	redisErr := errors.New("redis unavailable")
	queue := &wikiEnqueueFailureTaskQueue{wikiErr: redisErr}
	svc, repo := newWikiEnqueueTestService(id, pending, queue)
	tracker, db := setupSpanTrackerTest(t)
	svc.spanTracker = tracker
	ctx := types.WithTaskRetryMetadata(context.Background(), 0, 3)
	_, attempt, err := tracker.OpenAttempt(ctx, id, "")
	require.NoError(t, err)
	task := newWikiEnqueuePostProcessTask(t, id)
	require.ErrorIs(t, svc.Handle(ctx, task), redisErr)
	require.Equal(t, 1, pending.seedCalls)
	require.Equal(t, 2, repo.expectedSubtasks)
	// A second failed trigger used to close the root even though queue budget remained.
	require.ErrorIs(t, svc.Handle(types.WithTaskRetryMetadata(ctx, 1, 3), task), redisErr)
	status, code, _ := rootSpan(t, db, id, attempt)
	require.Equal(t, types.SpanStatusRunning, status)
	require.Empty(t, code)
	queue.wikiErr = nil
	require.NoError(t, svc.Handle(types.WithTaskRetryMetadata(ctx, 2, 3), task))
	status, code, message := rootSpan(t, db, id, attempt)
	require.Equal(t, types.SpanStatusDone, status)
	require.Empty(t, code)
	require.Empty(t, message)
	require.Equal(t, 1, pending.seedCalls, "no new durable Wiki operation on trigger retry")
	require.Equal(t, 2, repo.expectedSubtasks, "retain the original finalizing counter")
	require.Equal(t, []string{
		types.TypeSummaryGeneration, types.TypeWikiIngest, types.TypeWikiIngest, types.TypeWikiIngest,
	}, queue.taskTypes)
}

func TestPostprocessRetryHandoffRootContract(t *testing.T) {
	const id = "wiki-handoff-root"
	dbErr := errors.New("pending transaction unavailable")
	pending := &wikiEnqueueFailurePendingRepo{seedErr: dbErr}
	queue := &wikiEnqueueFailureTaskQueue{}
	svc, repo := newWikiEnqueueTestService(id, pending, queue)
	tracker, db := setupSpanTrackerTest(t)
	svc.spanTracker = tracker
	ctx := types.WithTaskRetryMetadata(context.Background(), 0, 3)
	_, attempt, err := tracker.OpenAttempt(ctx, id, "")
	require.NoError(t, err)
	task := newWikiEnqueuePostProcessTask(t, id)
	require.ErrorIs(t, svc.Handle(ctx, task), dbErr)
	status, code, _ := rootSpan(t, db, id, attempt)
	require.Equal(t, types.SpanStatusRunning, status)
	require.Empty(t, code)
	require.Equal(t, types.ParseStatusProcessing, repo.knowledge.ParseStatus)
	require.Nil(t, pending.seededOp)
	require.Empty(t, queue.taskTypes)
	pending.seedErr = nil
	require.NoError(t, svc.Handle(types.WithTaskRetryMetadata(ctx, 1, 3), task))
	status, code, message := rootSpan(t, db, id, attempt)
	require.Equal(t, types.SpanStatusDone, status)
	require.Empty(t, code)
	require.Empty(t, message)
	require.NotNil(t, pending.seededOp)
	require.Equal(t, id, pending.seededOp.DedupKey)
	require.Equal(t, 2, repo.expectedSubtasks)
	require.Equal(t, []string{types.TypeSummaryGeneration, types.TypeWikiIngest}, queue.taskTypes)
}
