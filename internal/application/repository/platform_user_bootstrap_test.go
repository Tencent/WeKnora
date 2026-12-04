package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPlatformUserBootstrapFirstAdminConcurrent(t *testing.T) {
	userStatusBackends(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		repo := &userRepository{db: db}
		seedStatusUser(t, db, "disabled", false, false)
		seedStatusUser(t, db, "first", false, true)
		seedStatusUser(t, db, "second", false, true)
		granted, err := repo.BootstrapSystemAdmin(ctx, "disabled", "disabled@example.com")
		require.Error(t, err)
		require.False(t, granted)
		granted, err = repo.BootstrapSystemAdmin(ctx, "first", "wrong@example.com")
		require.Error(t, err)
		require.False(t, granted)
		type result struct {
			granted bool
			err     error
		}
		results := make(chan result, 2)
		for _, id := range []string{"first", "second"} {
			go func(id string) {
				ok, err := repo.BootstrapSystemAdmin(ctx, id, id+"@example.com")
				results <- result{ok, err}
			}(id)
		}
		count := 0
		for i := 0; i < 2; i++ {
			outcome := <-results
			require.NoError(t, outcome.err)
			if outcome.granted {
				count++
			}
		}
		require.Equal(t, 1, count)
		var admins int64
		require.NoError(t, db.Model(&types.User{}).Where("is_system_admin = ?", true).Count(&admins).Error)
		require.EqualValues(t, 1, admins)
		for _, id := range []string{"first", "second"} {
			granted, err = repo.BootstrapSystemAdmin(ctx, id, id+"@example.com")
			require.NoError(t, err)
			require.False(t, granted)
		}
	})
}
