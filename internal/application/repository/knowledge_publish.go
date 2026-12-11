package repository

import (
	"context"
	"fmt"

	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// PublishKnowledgeIndex commits only the fields owned by index publication.
// Computing the delta under the same lock makes a repeated delivery charge
// once, while a failed tenant write rolls the document state back as well.
func (r *knowledgeRepository) PublishKnowledgeIndex(
	ctx context.Context, knowledge *types.Knowledge, attempt int,
) (bool, int64, error) {
	var applied bool
	var delta int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// A no-op UPDATE acquires the writer lock on SQLite as well as a row
		// lock on PostgreSQL. Never use Save here: it can insert deleted rows.
		row := tx.Model(&types.Knowledge{}).Where(
			"id = ? AND tenant_id = ? AND knowledge_base_id = ? AND COALESCE(file_path, '') = ? AND parse_status = ?",
			knowledge.ID, knowledge.TenantID, knowledge.KnowledgeBaseID,
			knowledge.FilePath, types.ParseStatusProcessing)
		locked := row.UpdateColumn("storage_size", gorm.Expr("storage_size"))
		if locked.Error != nil {
			return locked.Error
		}
		if locked.RowsAffected == 0 {
			return nil
		}
		if attempt > 0 {
			var latest int
			if err := tx.Model(&types.KnowledgeProcessingSpan{}).Where("knowledge_id = ?", knowledge.ID).
				Select("COALESCE(MAX(attempt), 0)").Scan(&latest).Error; err != nil {
				return err
			}
			if latest > attempt {
				return nil
			}
		}
		var stored struct{ StorageSize int64 }
		if err := tx.Model(&types.Knowledge{}).Where("id = ? AND tenant_id = ?", knowledge.ID, knowledge.TenantID).
			Select("storage_size").Take(&stored).Error; err != nil {
			return err
		}
		delta = knowledge.StorageSize - stored.StorageSize
		if err := row.Updates(map[string]any{
			"parse_status": knowledge.ParseStatus, "enable_status": knowledge.EnableStatus,
			"summary_status": knowledge.SummaryStatus, "storage_size": knowledge.StorageSize,
			"processed_at": knowledge.ProcessedAt, "updated_at": knowledge.UpdatedAt,
			"embedding_model_id": knowledge.EmbeddingModelID, "description": knowledge.Description,
			"error_message": common.CleanInvalidUTF8(knowledge.ErrorMessage),
		}).Error; err != nil {
			return err
		}
		if delta != 0 {
			result := tx.Model(&types.Tenant{}).Where("id = ?", knowledge.TenantID).
				UpdateColumn("storage_used", gorm.Expr(
					"CASE WHEN storage_used + ? < 0 THEN 0 ELSE storage_used + ? END", delta, delta))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return fmt.Errorf("publish knowledge index: tenant not found")
			}
		}
		applied = true
		return nil
	})
	if err != nil {
		return false, 0, err
	}
	return applied, delta, nil
}
