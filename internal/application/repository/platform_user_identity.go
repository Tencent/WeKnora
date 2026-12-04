package repository

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// IsExternalAccount uses the existing identity binding as the authority.
func (r *userRepository) IsExternalAccount(ctx context.Context, userID string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&types.ExternalIdentity{}).Where("user_id = ?", userID).Count(&count).Error
	return count > 0, err
}
