package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type recordingTaskCleaner struct {
	fakeTaskInspector
	calls  int
	tenant uint64
	limits map[string]int
}

func (r *recordingTaskCleaner) ScheduleKnowledgeCleanup(_ context.Context, tenant uint64, limits map[string]int) {
	r.calls++
	r.tenant, r.limits = tenant, limits
}

func TestCancelSchedulesCleanupOnlyAfterCommit(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	require.NoError(t, db.AutoMigrate(&types.KnowledgeProcessingSpan{}, &types.TaskPendingOp{}))
	seedKnowledge(t, db, summaryKnowledge())
	cleaner := &recordingTaskCleaner{}
	svc := &knowledgeService{repo: repository.NewKnowledgeRepository(db), taskInspector: cleaner}
	ctx := types.WithExecutionTenant(context.Background(), 1)
	// An old admin selection must not cancel the current attempt.
	_, err := svc.CancelKnowledgeParseAttempt(ctx, "k-1", 2)
	require.Error(t, err)
	require.Zero(t, cleaner.calls)
	row, err := svc.repo.GetKnowledgeByID(ctx, 1, "k-1")
	require.NoError(t, err)
	require.NotEqual(t, types.ParseStatusCancelled, row.ParseStatus)

	// A stale attempt fails the database fence. No cleanup can be scheduled.
	svc.spanTracker = newAttemptTracker(5)
	_, err = svc.CancelKnowledgeParse(ctx, "k-1")
	require.Error(t, err)
	require.Zero(t, cleaner.calls)

	svc.spanTracker = newAttemptTracker(0)
	for i := 1; i <= 2; i++ {
		row, err := svc.CancelKnowledgeParse(ctx, "k-1")
		require.NoError(t, err)
		require.Equal(t, types.ParseStatusCancelled, row.ParseStatus)
		require.Equal(t, i, cleaner.calls)
		require.Equal(t, uint64(1), cleaner.tenant)
		require.Equal(t, map[string]int{"k-1": 1}, cleaner.limits)
	}
}

func TestDeleteBatchesClaimedRowsAndPreservesConcurrentChanges(t *testing.T) {
	for _, change := range []string{"subtask progress", "moved", "replacement"} {
		t.Run(change, func(t *testing.T) {
			f := newDocumentWriteFixture(t)
			require.NoError(t, f.db.Model(&types.Knowledge{}).Where("tenant_id = ?", 7).Updates(map[string]any{
				"knowledge_base_id": "kb", "parse_status": types.ParseStatusFinalizing, "pending_subtasks_count": 4,
			}).Error)
			cleaner := &recordingTaskCleaner{}
			f.svc.taskInspector, f.svc.spanTracker = cleaner, newAttemptTracker(1, 3)
			plan, err := f.svc.planKnowledgeDelete(f.ctx, []string{"doc", "other-doc"})
			require.NoError(t, err)
			updates := map[string]any{"updated_at": time.Now().Add(time.Second), "pending_subtasks_count": 3}
			switch change {
			case "moved":
				updates["knowledge_base_id"] = "other"
			case "replacement":
				updates["file_path"] = "new-file"
			}
			require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "other-doc").Updates(updates).Error)
			err = f.svc.markDeleting(plan)
			require.Equal(t, 1, cleaner.calls)
			require.Equal(t, uint64(7), cleaner.tenant)
			if change == "subtask progress" {
				require.NoError(t, err)
				require.Equal(t, map[string]int{"doc": 2, "other-doc": 4}, cleaner.limits)
			} else {
				require.Error(t, err)
				require.Equal(t, map[string]int{"doc": 2}, cleaner.limits)
			}
			row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "other-doc")
			require.NoError(t, err)
			require.Equal(t, 3, row.PendingSubtasksCount)
			if change == "subtask progress" {
				require.Equal(t, types.ParseStatusDeleting, row.ParseStatus)
			} else {
				require.Equal(t, types.ParseStatusFinalizing, row.ParseStatus)
			}
		})
	}
}

func TestDeleteClaimAfterLastSubtaskCompletes(t *testing.T) {
	f := newDocumentWriteFixture(t)
	require.NoError(t, f.db.AutoMigrate(&types.KnowledgeProcessingSpan{}))
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Updates(map[string]any{
		"parse_status": types.ParseStatusFinalizing, "pending_subtasks_count": 1,
	}).Error)
	plan, err := f.svc.planKnowledgeDelete(f.ctx, []string{"doc"})
	require.NoError(t, err)
	_, promoted, err := f.repo.FinalizeSubtask(f.ctx, "doc", 0)
	require.NoError(t, err)
	require.True(t, promoted)
	require.NoError(t, f.svc.markDeleting(plan))
	row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusDeleting, row.ParseStatus)
	require.Zero(t, row.PendingSubtasksCount)
	require.NotNil(t, row.ProcessedAt)
}

func TestCancelLegacyAttemptZeroAndReparseCleanupRouting(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	require.NoError(t, db.AutoMigrate(&types.KnowledgeProcessingSpan{}, &types.TaskPendingOp{}))
	seedKnowledge(t, db, summaryKnowledge())
	require.NoError(t, db.Create(&types.KnowledgeProcessingSpan{
		KnowledgeID: "k-1", Attempt: 1, SpanID: "span-1", Name: "document.parse",
		Kind: types.SpanKindRoot, Status: types.SpanStatusRunning,
	}).Error)

	cleaner := &recordingTaskCleaner{}
	svc := &knowledgeService{repo: repository.NewKnowledgeRepository(db), taskInspector: cleaner}
	ctx := types.WithExecutionTenant(context.Background(), 1)

	// An explicit versioned attempt 1 (without adopted_legacy) must reject stale attempt=0.
	svc.spanTracker = newAttemptTracker(1)
	_, err := svc.CancelKnowledgeParseAttempt(ctx, "k-1", 0)
	require.Error(t, err)
	require.Zero(t, cleaner.calls)

	// A pre-upgrade task adopted as attempt 2 carries adopted_legacy=true and remains cancellable.
	require.NoError(t, db.Create(&types.KnowledgeProcessingSpan{
		KnowledgeID: "k-1", Attempt: 2, SpanID: "span-2", Name: "document.parse",
		Kind: types.SpanKindRoot, Status: types.SpanStatusRunning,
		Metadata: types.JSONMap{"adopted_legacy": true},
	}).Error)
	svc.spanTracker = newAttemptTracker(2)
	row, err := svc.CancelKnowledgeParseAttempt(ctx, "k-1", 0)
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusCancelled, row.ParseStatus)
	require.Equal(t, 1, cleaner.calls)
	require.Equal(t, map[string]int{"k-1": 3}, cleaner.limits)

	// Reparse old-attempt cleanup must route through KnowledgeTaskCleaner, not sync scans.
	svc.dequeueBeforeAttempt(ctx, 1, "k-1", 3)
	require.Equal(t, 2, cleaner.calls)
	require.Equal(t, uint64(1), cleaner.tenant)
	require.Equal(t, map[string]int{"k-1": 3}, cleaner.limits)
}
