package repository

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *knowledgeRepository) CaptureUploadKnowledgeID(ctx context.Context, kbID, userID, uploadID string) (string, error) {
	var knowledgeID string
	err := r.db.WithContext(ctx).Table("knowledge_upload_receipts").
		Where("knowledge_base_id = ? AND user_id = ? AND upload_id = ?", kbID, userID, uploadID).
		Select("knowledge_id").Scan(&knowledgeID).Error
	return knowledgeID, err
}

func (r *knowledgeRepository) SaveKnowledgeUploadReceipt(
	ctx context.Context, knowledge *types.Knowledge, userID, uploadID string, duplicate bool,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if duplicate {
			result := tx.Model(&types.Knowledge{}).
				Where("id = ? AND knowledge_base_id = ? AND tenant_id = ?",
					knowledge.ID, knowledge.KnowledgeBaseID, knowledge.TenantID).
				Update("created_at", time.Now())
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return ErrKnowledgeNotFound
			}
		} else {
			knowledge.ErrorMessage = common.CleanInvalidUTF8(knowledge.ErrorMessage)
			if err := tx.Create(knowledge).Error; err != nil {
				return err
			}
		}

		receipt := map[string]any{
			"knowledge_base_id": knowledge.KnowledgeBaseID,
			"user_id":           userID,
			"upload_id":         uploadID,
			"knowledge_id":      knowledge.ID,
		}
		result := tx.Table("knowledge_upload_receipts").Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "knowledge_base_id"}, {Name: "user_id"}, {Name: "upload_id"}},
			DoNothing: true,
		}).Create(receipt)
		if result.Error != nil || result.RowsAffected != 0 {
			return result.Error
		}

		// Replaying a receipt for the same document is safe. A reused ID
		// for a different document rolls back the entire transaction.
		var count int64
		if err := tx.Table("knowledge_upload_receipts").Where(receipt).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return types.ErrCaptureUploadIDConflict
		}
		return nil
	})
}
