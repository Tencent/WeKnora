package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func importPersonalV2(
	t *testing.T,
	f *personalRecoveryFixture,
	ctx context.Context,
	link string,
) (*types.FeishuPersonalImport, error) {
	t.Helper()
	_, _, ref, err := f.s.ResolveCredentialReference(ctx, types.FeishuUserOAuth, "")
	require.NoError(t, err)
	return f.s.ImportWithIdentity(ctx, "kb", link, types.FeishuUserOAuth, ref)
}

func TestFeishuBatchRetryPolicyUnpublishedErrorCategories(t *testing.T) {
	require.Equal(t, "source_identity_conflict", feishuV2Error(repository.ErrPersonalAuthModeConflict))
	require.Equal(t, "already_imported_by_another_user", feishuV2Error(repository.ErrPersonalAlreadyImported))
	require.Equal(t, "update_not_open", feishuV2Error(repository.ErrPersonalUpdateDisabled))
	require.Equal(t, "review_required", feishuV2Error(repository.ErrPersonalReviewRequired))

	require.Equal(
		t,
		"already_imported_by_another_user",
		feishuBatchRefusalReason(repository.ErrPersonalAlreadyImported),
	)
	require.Equal(t, "update_not_open", feishuBatchRefusalReason(repository.ErrPersonalUpdateDisabled))
	require.Equal(t, "review_required", feishuBatchRefusalReason(repository.ErrPersonalReviewRequired))
	require.Equal(t, "source_managed", feishuBatchRefusalReason(repository.ErrPersonalSourceManaged))
	require.Equal(t, "attempt_busy", feishuBatchRefusalReason(repository.ErrPersonalBusy))
	require.Equal(t, "attempt_fence_lost", feishuBatchRefusalReason(repository.ErrPersonalFence))
	require.Equal(t, "identity_changed", feishuBatchRefusalReason(repository.ErrPersonalIdentity))
	require.Equal(
		t,
		"operation_failed",
		feishuBatchRefusalReason(errors.New("raw secret token https://example.com/secret")),
	)

	for _, category := range []string{
		"source_identity_conflict",
		"already_imported_by_another_user",
		"update_not_open",
		"review_required",
	} {
		require.False(t, canRetryFeishuBatchItem(types.FeishuBatchItem{
			Status:        "blocked",
			ErrorCategory: category,
			RetryCount:    0,
		}), "category %s must not be retryable", category)
	}
	require.True(t, canRetryFeishuBatchItem(types.FeishuBatchItem{
		Status:        "failed",
		ErrorCategory: "temporary_failure",
		RetryCount:    0,
	}))
}

func TestFeishuV2PostgresPersonalAcquisitionReadmissionCrossUserTakeover(t *testing.T) {
	f, originalBatch, oldAttempt := failedAcquisitionFixture(t)
	require.NoError(t, f.db.AutoMigrate(&types.AuditLog{}))
	var oldResource types.FeishuPersonalResource
	require.NoError(t, f.db.Where("import_id = ?", oldAttempt.ImportID).Take(&oldResource).Error)
	oldGen := oldResource.Generation

	// User B imports the same document into the same KB via QuickImport + ReconcileBatches.
	ctxB := f.userContext("B")
	batchB, err := f.s.QuickImport(ctxB, "kb", "cross-user-takeover", []string{"https://test.feishu.cn/file/real"})
	require.NoError(t, err)
	require.NoError(t, f.s.ReconcileBatches(context.Background()))

	// Verify old import and attempt are retired (zero-delete) with audit log.
	var oldImport types.FeishuPersonalImport
	require.NoError(t, f.db.Where("id = ?", oldAttempt.ImportID).Take(&oldImport).Error)
	require.Equal(t, "obsolete", oldImport.Status)
	require.Empty(t, oldImport.KnowledgeID)

	var retiredAttempt types.FeishuPersonalAttempt
	require.NoError(t, f.db.Where("id = ?", oldAttempt.ID).Take(&retiredAttempt).Error)
	require.Equal(t, "obsolete", retiredAttempt.Status)
	require.Equal(t, "retry_exhausted", retiredAttempt.LastErrorCategory)

	var updatedOldRes types.FeishuPersonalResource
	require.NoError(t, f.db.Where("import_id = ?", oldAttempt.ImportID).Take(&updatedOldRes).Error)
	require.Equal(t, oldGen+1, updatedOldRes.Generation)
	require.Equal(t, oldAttempt.ID, updatedOldRes.CurrentAttemptID)

	var oldOp types.TaskPendingOp
	require.NoError(t, f.db.Where("scope = ? AND scope_id = ?",
		types.KnowledgeDispatchScope, oldAttempt.CandidateVersionID).Take(&oldOp).Error)
	require.Equal(t, "obsolete", oldOp.Op)

	var auditCount int64
	require.NoError(t, f.db.Model(&types.AuditLog{}).
		Where("action = ? AND target_id = ? AND actor_user_id = ?",
			"feishu.unpublished_failed_import_retired", oldAttempt.ImportID, "B").
		Count(&auditCount).Error)
	require.EqualValues(t, 1, auditCount)

	// Historical batch A renders as failed/needs_attention and cannot be retried.
	viewA, err := f.s.Batch(f.ctx, originalBatch.Batch.ID)
	require.NoError(t, err)
	require.Len(t, viewA.Items, 1)
	require.Equal(t, "failed", viewA.Items[0].Status)
	require.Equal(t, "needs_attention", viewA.Items[0].Stage)
	require.False(t, viewA.Items[0].CanRetry)
	require.False(t, viewA.Items[0].Stalled)
	require.Error(t, f.s.RetryBatch(f.ctx, originalBatch.Batch.ID))

	// User B's import was admitted and processes cleanly.
	var itemB types.FeishuBatchItem
	require.NoError(t, f.db.Where("id = ?", batchB.Items[0].ID).Take(&itemB).Error)
	require.Equal(t, "dispatched", itemB.Status)
	require.NotEmpty(t, itemB.ImportID)
	require.NotEqual(t, oldAttempt.ImportID, itemB.ImportID)

	var resB types.FeishuPersonalResource
	require.NoError(t, f.db.Where("import_id = ?", itemB.ImportID).Take(&resB).Error)
	require.NoError(t, f.p.Process(ctxB, f.payload(resB.CurrentAttemptID)))
	require.Equal(t, "index_pending", mustPersonalAttempt(t, f, resB.CurrentAttemptID).Status)
}

func TestFeishuV2PostgresPersonalAcquisitionReadmissionSameUserRevisionChanged(t *testing.T) {
	f, _, oldAttempt := failedAcquisitionFixture(t)
	require.NoError(t, f.db.AutoMigrate(&types.AuditLog{}))

	// Upstream Feishu document revision advances while the previous import never published.
	f.revision.Store(2)
	imported, err := importPersonalV2(t, f, f.ctx, "https://test.feishu.cn/file/real")
	require.NoError(t, err)
	require.Equal(t, oldAttempt.ImportID, imported.ID)
	require.NotEqual(t, oldAttempt.ID, imported.AttemptID)

	var prevAttempt types.FeishuPersonalAttempt
	require.NoError(t, f.db.Where("id = ?", oldAttempt.ID).Take(&prevAttempt).Error)
	require.Equal(t, "obsolete", prevAttempt.Status)

	nextAttempt := mustPersonalAttempt(t, f, imported.AttemptID)
	require.Equal(t, "2", nextAttempt.Revision)
	require.NoError(t, f.p.Process(f.ctx, f.payload(nextAttempt.ID)))
	require.Equal(t, "index_pending", mustPersonalAttempt(t, f, nextAttempt.ID).Status)

	// Once published, a further revision change MUST still be rejected with ErrPersonalUpdateDisabled.
	f.revision.Store(3)
	_, err = importPersonalV2(t, f, f.ctx, "https://test.feishu.cn/file/real")
	require.ErrorIs(t, err, repository.ErrPersonalUpdateDisabled)

	// Batch path maps ErrPersonalUpdateDisabled to update_not_open and marks non-retryable.
	blockedBatch, err := f.s.QuickImport(
		f.ctx, "kb", "published-update-blocked", []string{"https://test.feishu.cn/file/real"},
	)
	require.NoError(t, err)
	require.NoError(t, f.s.ReconcileBatches(context.Background()))
	view, err := f.s.Batch(f.ctx, blockedBatch.Batch.ID)
	require.NoError(t, err)
	require.Len(t, view.Items, 1)
	require.Equal(t, "blocked", view.Items[0].Status)
	require.Equal(t, "update_not_open", view.Items[0].ErrorCategory)
	require.False(t, view.Items[0].CanRetry)
	require.ErrorIs(t, f.s.RetryBatch(f.ctx, blockedBatch.Batch.ID), ErrFeishuBatchNotRetryable)
}

func TestFeishuV2PostgresPersonalAcquisitionReadmissionProtectedStates(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  func(t *testing.T, f *personalRecoveryFixture, attempt *types.FeishuPersonalAttempt)
		wantErr error
	}{
		{
			name: "published_knowledge_id",
			mutate: func(t *testing.T, f *personalRecoveryFixture, attempt *types.FeishuPersonalAttempt) {
				require.NoError(t, f.db.Model(&types.FeishuPersonalImport{}).
					Where("id = ?", attempt.ImportID).
					Updates(map[string]any{"knowledge_id": attempt.LogicalKnowledgeID, "status": "synced"}).Error)
			},
			wantErr: repository.ErrPersonalAlreadyImported,
		},
		{
			name: "active_lease",
			mutate: func(t *testing.T, f *personalRecoveryFixture, attempt *types.FeishuPersonalAttempt) {
				until := time.Now().Add(5 * time.Minute)
				require.NoError(t, f.db.Model(&types.FeishuPersonalAttempt{}).
					Where("id = ?", attempt.ID).
					Updates(map[string]any{"owner_nonce": "live-nonce", "lease_until": &until}).Error)
			},
			wantErr: repository.ErrPersonalBusy,
		},
		{
			name: "orphan_knowledge_artifact",
			mutate: func(t *testing.T, f *personalRecoveryFixture, attempt *types.FeishuPersonalAttempt) {
				require.NoError(t, f.db.Create(&types.Knowledge{
					ID: attempt.LogicalKnowledgeID, TenantID: 1, KnowledgeBaseID: "kb", Title: "orphan",
					Type: "file", ParseStatus: "failed", EnableStatus: "disabled",
				}).Error)
			},
			wantErr: repository.ErrPersonalReviewRequired,
		},
		{
			name: "receipt_artifact",
			mutate: func(t *testing.T, f *personalRecoveryFixture, attempt *types.FeishuPersonalAttempt) {
				require.NoError(t, f.db.Create(&types.TaskPendingOp{
					TenantID: 1, Scope: types.PersonalExactReceiptScope, ScopeID: attempt.LogicalKnowledgeID,
					TaskType: "knowledge:exact_receipt", Op: "staging", DedupKey: "orphan-receipt",
					Payload: []byte(`{}`),
				}).Error)
			},
			wantErr: repository.ErrPersonalReviewRequired,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _, attempt := failedAcquisitionFixture(t)
			require.NoError(t, f.db.AutoMigrate(&types.AuditLog{}))
			tc.mutate(t, f, attempt)
			_, err := importPersonalV2(t, f, f.userContext("B"), "https://test.feishu.cn/file/real")
			require.ErrorIs(t, err, tc.wantErr)
			var countB int64
			require.NoError(t, f.db.Model(&types.FeishuPersonalImport{}).
				Where("user_id = ?", "B").Count(&countB).Error)
			require.Zero(t, countB)
		})
	}
}

func TestFeishuV2PostgresPersonalAcquisitionReadmissionConcurrentCrossUserTakeover(t *testing.T) {
	f, _, _ := failedAcquisitionFixture(t)
	require.NoError(t, f.db.AutoMigrate(&types.AuditLog{}))
	f.revision.Store(2)

	var wg sync.WaitGroup
	results := make(chan error, 2)
	callers := []context.Context{f.ctx, f.userContext("B")}
	for _, ctx := range callers {
		wg.Add(1)
		go func(c context.Context) {
			defer wg.Done()
			_, err := importPersonalV2(t, f, c, "https://test.feishu.cn/file/real")
			results <- err
		}(ctx)
	}
	wg.Wait()
	close(results)

	var successes, conflicts int
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, repository.ErrPersonalAlreadyImported) {
			conflicts++
		} else {
			t.Fatalf("unexpected concurrent takeover error: %v", err)
		}
	}
	require.Equal(t, 1, successes, "exactly one concurrent caller must win takeover")
	require.Equal(t, 1, conflicts, "the losing caller must receive ErrPersonalAlreadyImported")

	var activeCount int64
	require.NoError(t, f.db.Model(&types.FeishuPersonalImport{}).
		Where("kb_id = ? AND status <> ?", "kb", "obsolete").
		Count(&activeCount).Error)
	require.EqualValues(t, 1, activeCount, "exactly one non-obsolete import row must exist")
}
