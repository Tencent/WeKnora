package repository

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

func (r *userRepository) PlatformEmployeeNo(ctx context.Context, userID string) (string, error) {
	var identity types.ExternalIdentity
	query := r.db.WithContext(ctx).Where("user_id=? AND provider='sourceid'", userID).
		Order("last_login_at DESC").Limit(1).Find(&identity)
	if query.Error != nil {
		return "", query.Error
	}
	if identity.EmployeeNo != "" {
		return identity.EmployeeNo, nil
	}
	var enrollment types.SourceIDEnrollment
	err := r.db.WithContext(ctx).Where("user_id=?", userID).Order("created_at DESC").Limit(1).Find(&enrollment).Error
	return enrollment.EmployeeNo, err
}

// IsExternalAccount uses the existing identity binding as the authority.
func (r *userRepository) IsExternalAccount(ctx context.Context, userID string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&types.ExternalIdentity{}).Where("user_id = ?", userID).Count(&count).Error
	return count > 0, err
}
