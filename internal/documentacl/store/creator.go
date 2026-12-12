package store

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type creatorRow struct {
	TenantID    int64
	KnowledgeID string
	UserID      string
}

func (creatorRow) TableName() string { return "acl_document_creators" }

// RecordCreator must run inside the transaction that creates the native
// document. Only a trusted adapter may supply the authenticated user ID.
// Repeated identical writes are harmless; creator replacement is refused.
func RecordCreator(ctx context.Context, tx *gorm.DB, tenant int64, document, user string) error {
	if tx == nil || tx.Statement == nil || !validDocument(tenant, document) || !validDocument(tenant, user) {
		return ErrInvalid
	}
	if _, ok := tx.Statement.ConnPool.(gorm.TxCommitter); !ok {
		return ErrInvalid
	}
	row := creatorRow{TenantID: tenant, KnowledgeID: document, UserID: user}
	result := tx.WithContext(ctx).
		Clauses(
			clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "knowledge_id"}}, DoNothing: true},
		).
		Create(&row)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 1 {
		return nil
	}
	var existing creatorRow
	if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("tenant_id = ? AND knowledge_id = ?", tenant, document).Take(&existing).Error; err != nil {
		return err
	}
	if existing.UserID != user {
		return ErrConflict
	}
	return nil
}

// Creator returns the persisted creator for the tenant's document.
func (s *Store) Creator(ctx context.Context, tenant int64, document string) (string, error) {
	if !validDocument(tenant, document) {
		return "", ErrInvalid
	}
	var row creatorRow
	err := s.db.WithContext(ctx).Where("tenant_id = ? AND knowledge_id = ?", tenant, document).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return row.UserID, nil
}
