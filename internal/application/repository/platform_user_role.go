package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

var ErrUserVersionConflict = errors.New("account changed; refresh before retrying")

// GrantSystemAdmin uses the same lock order as disable and revoke.
func (r *userRepository) GrantSystemAdmin(ctx context.Context, id string) (*types.User, error) {
	var user types.User
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockSystemAdmins(tx); err != nil {
			return err
		}
		if err := lockUserRows(tx).Where("id = ?", id).First(&user).Error; err != nil {
			return err
		}
		if expected, ok := ctx.Value(types.PlatformUserExpectedVersionKey{}).(time.Time); ok &&
			!user.UpdatedAt.Equal(expected) {
			return ErrUserVersionConflict
		}
		if user.IsSystemAdmin {
			return nil
		}
		user.IsSystemAdmin = true
		user.UpdatedAt = time.Now().UTC().Truncate(time.Microsecond)
		return tx.Model(&user).
			Updates(map[string]interface{}{"is_system_admin": true, "updated_at": user.UpdatedAt}).
			Error
	})
	return &user, err
}
