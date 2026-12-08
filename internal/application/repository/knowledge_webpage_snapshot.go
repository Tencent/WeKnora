package repository

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *knowledgeRepository) SaveKnowledgeWebpageSnapshot(
	ctx context.Context, knowledge *types.Knowledge, snapshot *types.KnowledgeWebpageSnapshot,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize with the knowledge row so a concurrent deletion or change
		// of source cannot leave a snapshot attached to the wrong revision.
		var current struct{ ID string }
		err := tx.Model(&types.Knowledge{}).Select("id").
			Where("id = ? AND tenant_id = ? AND knowledge_base_id = ?",
				knowledge.ID, knowledge.TenantID, knowledge.KnowledgeBaseID).
			Where("type = 'url' AND source = ? AND parse_status = ?", snapshot.SourceURL, types.ParseStatusProcessing).
			Clauses(clause.Locking{Strength: "UPDATE"}).Take(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "knowledge_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"source_url", "attempt", "markdown", "captured_at", "truncated"}),
			Where: clause.Where{Exprs: []clause.Expression{
				gorm.Expr("knowledge_webpage_snapshots.attempt <= excluded.attempt"),
			}},
		}).Create(snapshot).Error
	})
}

func (r *knowledgeRepository) GetKnowledgeWebpageSnapshot(
	ctx context.Context, knowledge *types.Knowledge,
) (*types.KnowledgeWebpageSnapshot, error) {
	var snapshot types.KnowledgeWebpageSnapshot
	err := r.db.WithContext(ctx).Select("knowledge_webpage_snapshots.*").
		Joins("JOIN knowledges k ON k.id = knowledge_webpage_snapshots.knowledge_id").
		Where("k.id = ? AND k.tenant_id = ? AND k.knowledge_base_id = ?",
			knowledge.ID, knowledge.TenantID, knowledge.KnowledgeBaseID).
		Where("k.type = 'url' AND k.deleted_at IS NULL AND k.parse_status <> ?", types.ParseStatusDeleting).
		Where("k.source = knowledge_webpage_snapshots.source_url").
		Take(&snapshot).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &snapshot, err
}
