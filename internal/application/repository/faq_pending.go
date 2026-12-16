package repository

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ApplyFAQChanges commits the field edits and their retry records together.
// No retriever calls may run inside this transaction.
func (r *taskPendingOpsRepository) ApplyFAQChanges(ctx context.Context,
	write func(interfaces.ChunkRepository) ([]*types.TaskPendingOp, error),
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ops, err := write(NewChunkRepository(tx))
		if err != nil || len(ops) == 0 {
			return err
		}
		for _, op := range ops {
			if err := preparePendingOp(op); err != nil {
				return err
			}
		}
		return tx.CreateInBatches(ops, 500).Error
	})
}

// PendingFAQGroupIDs recovers the original targets after a tag move. A retry
// against the old tag alone would now match zero rows.
func (r *taskPendingOpsRepository) PendingFAQGroupIDs(ctx context.Context, kb *types.KnowledgeBase,
	group string,
) ([]string, error) {
	var ids []string
	err := faqPending(r.db.WithContext(ctx), kb).
		Where("payload ->> 'group' = ?", group).
		Distinct("dedup_key").Pluck("dedup_key", &ids).Error
	return ids, err
}

func faqPending(db *gorm.DB, kb *types.KnowledgeBase) *gorm.DB {
	return db.Model(&types.TaskPendingOp{}).
		Where("tenant_id = ? AND task_type = ?", kb.TenantID, types.TaskFAQSyncFields).
		Where("scope = ? AND scope_id = ?", types.TaskScopeKnowledgeBase, kb.ID)
}

// ClaimFAQChanges locks only the requested chunks' pending rows. All siblings
// for a chunk must be claimed together, including edits from other requests.
func (r *taskPendingOpsRepository) ClaimFAQChanges(ctx context.Context, kb *types.KnowledgeBase,
	ids []string, staleBefore time.Time,
) ([]*types.TaskPendingOp, error) {
	var ops []*types.TaskPendingOp
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		q := faqPending(tx, kb).Where("dedup_key IN ?", ids).Order("id")
		if err := q.Clauses(clause.Locking{Strength: "UPDATE"}).Find(&ops).Error; err != nil {
			return err
		}
		now := time.Now().UTC()
		rows := make([]int64, 0, len(ops))
		for _, op := range ops {
			if op.ClaimedAt != nil && !op.ClaimedAt.Before(staleBefore) {
				return errors.New("FAQ index update already in progress, retry later")
			}
			rows = append(rows, op.ID)
			op.ClaimedAt = &now
			op.ClaimEpoch++
		}
		for batch := range slices.Chunk(rows, 500) {
			if err := tx.Model(&types.TaskPendingOp{}).Where("id IN ?", batch).
				Updates(map[string]any{
					"claimed_at": now, "claim_epoch": gorm.Expr("claim_epoch + 1"),
				}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ops, nil
}

// SettleFAQChanges must never release or acknowledge a newer claim. An ID
// alone is insufficient if a timed-out request resumes after a takeover.
func (r *taskPendingOpsRepository) SettleFAQChanges(ctx context.Context,
	ops []*types.TaskPendingOp, success bool,
) error {
	byEpoch := make(map[int64][]int64)
	for _, op := range ops {
		byEpoch[op.ClaimEpoch] = append(byEpoch[op.ClaimEpoch], op.ID)
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for epoch, ids := range byEpoch {
			for batch := range slices.Chunk(ids, 500) {
				q := tx.Model(&types.TaskPendingOp{}).
					Where("id IN ? AND claim_epoch = ? AND claimed_at IS NOT NULL", batch, epoch)
				var result *gorm.DB
				if success {
					result = q.Delete(&types.TaskPendingOp{})
				} else {
					result = q.Update("claimed_at", nil)
				}
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != int64(len(batch)) {
					return fmt.Errorf("FAQ index claim changed during synchronization")
				}
			}
		}
		return nil
	})
}
