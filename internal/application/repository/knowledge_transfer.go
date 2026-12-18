package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// ErrKnowledgeTransferConflict indicates the CAS row precondition did not match.
var ErrKnowledgeTransferConflict = errors.New("knowledge changed during transfer")

// UpdateKnowledgeForTransfer is a compare-and-swap checkpoint. Full-row Save
// could resurrect a deleted document or overwrite a concurrently moved row.
// Accounting changes are committed with the checkpoint, making retry cleanup
// safe even if the worker crashes between the database and queue operations.
func (r *knowledgeRepository) UpdateKnowledgeForTransfer(ctx context.Context, before, after *types.Knowledge) error {
	if before == nil || after == nil || before.ID == "" || before.ID != after.ID || before.TenantID == 0 ||
		before.TenantID != after.TenantID {
		return fmt.Errorf("invalid knowledge transfer checkpoint")
	}
	// PostgreSQL persists timestamps at microsecond precision. Keep the returned
	// checkpoint identical to storage so the next CAS in this task can match it.
	after.UpdatedAt = time.Now().UTC().Truncate(time.Microsecond)
	var storedUpdatedAt time.Time
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		checkpoint := tx.Model(&types.Knowledge{}).
			Where("id = ? AND tenant_id = ? AND knowledge_base_id = ? AND parse_status = ? AND "+
				"updated_at = ?",
				before.ID,
				before.TenantID,
				before.KnowledgeBaseID,
				before.ParseStatus,
				before.UpdatedAt)
		if tx.Name() == "postgres" &&
			(before.KnowledgeBaseID != after.KnowledgeBaseID || access.RejectMovingKnowledge(after) != nil) {
			// The policy writer locks this same row before changing ACL. The
			// marker predicate is rechecked if the write waits on that lock.
			checkpoint = checkpoint.Where(`NOT acl_protected AND NOT EXISTS (
				SELECT 1 FROM acl_document_policies p
				WHERE p.tenant_id = knowledges.tenant_id AND p.knowledge_id = knowledges.id
				  AND (p.mode <> 'inherit' OR p.status <> 'active')
			)`)
		}
		result := checkpoint.Updates(map[string]any{
			"knowledge_base_id": after.KnowledgeBaseID, "parse_status": after.ParseStatus,
			"metadata": after.Metadata, "storage_size": after.StorageSize, "updated_at": after.UpdatedAt,
			"enable_status": after.EnableStatus, "embedding_model_id": after.EmbeddingModelID,
			"description":   after.Description,
			"processed_at":  after.ProcessedAt,
			"error_message": after.ErrorMessage,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrKnowledgeTransferConflict
		}
		delta := after.StorageSize - before.StorageSize
		if delta != 0 {
			result := tx.Model(&types.Tenant{}).Where("id = ?", before.TenantID).
				UpdateColumn("storage_used",
					gorm.Expr("CASE WHEN storage_used + ? < 0 THEN 0 ELSE storage_used + ? END",
						delta,
						delta))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return fmt.Errorf("transfer tenant not found")
			}
		}
		var stored struct{ UpdatedAt time.Time }
		if err := tx.Model(&types.Knowledge{}).Select("updated_at").
			Where("id = ? AND tenant_id = ?", after.ID, after.TenantID).Take(&stored).Error; err != nil {
			return err
		}
		storedUpdatedAt = stored.UpdatedAt
		return nil
	})
	if err == nil {
		after.UpdatedAt = storedUpdatedAt
	}
	return err
}
