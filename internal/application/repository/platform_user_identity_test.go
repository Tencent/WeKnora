package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPlatformUserStaleStatusIsRejected(t *testing.T) {
	userStatusBackends(t, func(t *testing.T, db *gorm.DB) {
		seedStatusUser(t, db, "admin", true, true)
		seedStatusUser(t, db, "employee", false, true)
		r := &userRepository{db: db}
		var employee types.User
		require.NoError(t, db.First(&employee, "id=?", "employee").Error)
		old := employee.UpdatedAt
		ctx := context.WithValue(context.Background(), types.PlatformUserExpectedVersionKey{}, old)
		updated, err := r.SetUserActive(ctx, "employee", "admin", false)
		require.NoError(t, err)
		require.False(t, updated.IsActive)
		_, err = r.SetUserActive(ctx, "employee", "admin", true)
		require.ErrorIs(t, err, ErrUserVersionConflict)
		fresh := context.WithValue(context.Background(), types.PlatformUserExpectedVersionKey{}, updated.UpdatedAt)
		updated, err = r.SetUserActive(fresh, "employee", "admin", true)
		require.NoError(t, err)
		require.True(t, updated.IsActive)
		// The old version is rejected even when it asks for the current value.
		require.False(t, old.Equal(updated.UpdatedAt))
		_, err = r.SetUserActive(ctx, "employee", "admin", true)
		require.ErrorIs(t, err, ErrUserVersionConflict)
	})
}

func TestPlatformUserExternalIdentity(t *testing.T) {
	r, db := sourceIDTestDB(t)
	ctx := context.Background()
	u := &types.User{ID: "employee", Username: "employee", Email: "e@example.test", IsActive: true}
	require.NoError(t, r.CreateUser(ctx, u))
	external, err := r.IsExternalAccount(ctx, u.ID)
	require.NoError(t, err)
	require.False(t, external)
	require.NoError(
		t,
		db.Create(
			&types.ExternalIdentity{
				ID:         "binding",
				Provider:   "sourceid",
				Issuer:     "issuer",
				Subject:    "sub",
				EmployeeNo: "001",
				UserID:     u.ID,
				CreatedAt:  time.Now(),
			},
		).Error,
	)
	external, err = r.IsExternalAccount(ctx, u.ID)
	require.NoError(t, err)
	require.True(t, external)
}
