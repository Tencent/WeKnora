package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// IMDirectMessagePolicyRepository stores the per-tenant direct-message policy.
// It is read on every direct message and written rarely by an admin API.
type IMDirectMessagePolicyRepository struct {
	db *gorm.DB
}

// NewIMDirectMessagePolicyRepository constructs the repository.
func NewIMDirectMessagePolicyRepository(db *gorm.DB) *IMDirectMessagePolicyRepository {
	return &IMDirectMessagePolicyRepository{db: db}
}

// GetByTenant returns the policy of one tenant. A tenant without a row is not
// an error: it means the fail-closed default (no direct messages allowed).
func (r *IMDirectMessagePolicyRepository) GetByTenant(
	ctx context.Context, tenantID uint64,
) (*types.IMDirectMessagePolicy, error) {
	if tenantID == 0 {
		return nil, nil
	}
	var row types.IMDirectMessagePolicy
	err := r.db.WithContext(ctx).Where("tenant_id = ?", tenantID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// Upsert creates or replaces the policy of one tenant. Only the switch, the
// allowlist and updated_at are written so a concurrent writer cannot resurrect
// stale values.
func (r *IMDirectMessagePolicyRepository) Upsert(
	ctx context.Context, tenantID uint64, enabled bool, allowedOpenIDs string,
) error {
	if tenantID == 0 {
		return errors.New("tenant_id is required")
	}
	now := time.Now()
	row := map[string]interface{}{
		"id":               uuid.New().String(),
		"tenant_id":        tenantID,
		"enabled":          enabled,
		"allowed_open_ids": allowedOpenIDs,
		"created_at":       now,
		"updated_at":       now,
	}
	return r.db.WithContext(ctx).Model(&types.IMDirectMessagePolicy{}).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "tenant_id"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"enabled":          enabled,
			"allowed_open_ids": allowedOpenIDs,
			"updated_at":       now,
		}),
	}).Create(row).Error
}

// Delete removes the policy of one tenant, returning it to the fail-closed
// default. Deleting a row that does not exist is not an error.
func (r *IMDirectMessagePolicyRepository) Delete(ctx context.Context, tenantID uint64) error {
	if tenantID == 0 {
		return errors.New("tenant_id is required")
	}
	return r.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Delete(&types.IMDirectMessagePolicy{}).Error
}

// ListByTenant returns the policy rows of one tenant for the admin endpoint.
// At most one row exists per tenant.
func (r *IMDirectMessagePolicyRepository) ListByTenant(
	ctx context.Context, tenantID uint64,
) ([]types.IMDirectMessagePolicy, error) {
	if tenantID == 0 {
		return nil, nil
	}
	var rows []types.IMDirectMessagePolicy
	err := r.db.WithContext(ctx).
		Where("tenant_id = ?", tenantID).
		Order("updated_at DESC").
		Find(&rows).Error
	return rows, err
}
