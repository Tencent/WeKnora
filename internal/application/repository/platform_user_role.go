package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

var (
	// ErrUserVersionConflict rejects mutations based on a stale account version.
	ErrUserVersionConflict = errors.New("account changed; refresh before retrying")
	// ErrPlatformActorUnavailable rejects an actor whose administrator access was removed.
	ErrPlatformActorUnavailable = errors.New("platform administrator required")
)

// Recheck the web actor under the same administrator lock as the mutation.
// Background callers are internal operators; HTTP callers carry their user ID.
func verifyPlatformActor(ctx context.Context, tx *gorm.DB) error {
	actor, ok := types.UserIDFromContext(ctx)
	if !ok || actor == "" {
		return nil
	}
	var count int64
	if err := tx.Model(&types.User{}).Where("id=? AND is_active=true AND is_system_admin=true", actor).
		Count(&count).Error; err != nil {
		return err
	}
	if count != 1 {
		return ErrPlatformActorUnavailable
	}
	return nil
}

// GrantSystemAdmin uses the same lock order as disable and revoke.
func (r *userRepository) GrantSystemAdmin(ctx context.Context, id string) (*types.User, error) {
	var user types.User
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockSystemAdmins(tx); err != nil {
			return err
		}
		if err := verifyPlatformActor(ctx, tx); err != nil {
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

// BootstrapSystemAdmin grants the first administrator only, under the same locks
// as role/status mutations. It is used by the trusted startup hook, not an API.
func (r *userRepository) BootstrapSystemAdmin(ctx context.Context, id, email string) (bool, error) {
	granted := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		admins, err := lockSystemAdmins(tx)
		if err != nil {
			return err
		}
		if len(admins) > 0 {
			return nil
		}
		var user types.User
		if err := lockUserRows(tx).Where("id = ? AND email = ? AND is_active = ?", id, email, true).
			First(&user).Error; err != nil {
			return err
		}
		if err := tx.Model(&user).Updates(map[string]any{
			"is_system_admin": true, "updated_at": time.Now().UTC().Truncate(time.Microsecond),
		}).Error; err != nil {
			return err
		}
		granted = true
		return nil
	})
	return granted, err
}
