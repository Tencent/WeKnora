package repository

import (
	"encoding/json"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Serialize the control/legacy status writers with fenced sync settlement.
// Read only the metadata needed by the existing audit convention.
func lockDataSourceStatus(tx *gorm.DB, id string) (*types.DataSource, error) {
	query := tx.Model(&types.DataSource{}).Where("id=? AND deleted_at IS NULL", id)
	if tx.Name() == "sqlite" {
		if err := query.UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
			return nil, err
		}
	}
	var source types.DataSource
	err := query.Select("id,tenant_id,knowledge_base_id,status").
		Clauses(clause.Locking{Strength: "UPDATE"}).Take(&source).Error
	return &source, err
}

func auditDataSourceStatus(tx *gorm.DB, source *types.DataSource, oldStatus, newStatus, reason, writer string) error {
	if oldStatus == newStatus {
		return nil
	}
	// Lite/old-schema fixtures do not have the enterprise audit table. Production
	// inserts below are atomic with the status change; audit errors roll it back.
	if !tx.Migrator().HasTable(&types.AuditLog{}) {
		return nil
	}
	e, _ := types.SyncExecutionFromContext(tx.Statement.Context)
	details, _ := json.Marshal(map[string]any{
		"old": oldStatus, "new": newStatus, "reason": reason, "writer": writer,
		"sync_log_id": e.SyncLogID, "execution_generation": e.Generation,
	})
	return tx.Create(&types.AuditLog{
		TenantID: source.TenantID, Action: types.AuditAction("datasource.status_changed"),
		ScopeType: "knowledge_base", ScopeID: source.KnowledgeBaseID, TargetType: "data_source", TargetID: source.ID,
		Outcome: types.AuditOutcomeSuccess, Details: types.JSON(details), CreatedAt: time.Now().UTC(),
	}).Error
}
