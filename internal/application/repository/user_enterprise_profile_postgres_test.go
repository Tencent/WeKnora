package repository

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestEnterpriseProfilePostgresConcurrentAndRollback(t *testing.T) {
	db := sourceIDPostgresDB(t)
	r := &userRepository{db: db}
	up, err := os.ReadFile("../../../migrations/versioned/003058_user_enterprise_profiles.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(up)).Error)
	u := types.User{ID: uuid.NewString(), Username: "enterprise", Email: "fixture@example.test", IsActive: true}
	require.NoError(t, r.CreateUser(context.Background(), &u))
	require.NoError(
		t,
		db.Create(
			&types.ExternalIdentity{
				ID:         uuid.NewString(),
				Provider:   "sourceid",
				Issuer:     "issuer",
				Subject:    "subject",
				EmployeeNo: "001",
				UserID:     u.ID,
			},
		).Error,
	)
	var wg sync.WaitGroup
	results := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- r.SyncEnterpriseProfile(context.Background(), "issuer", "subject", u.ID,
				map[string]interface{}{"attributes": map[string]interface{}{"XM": "A", "RJXM": "B", "SZDW": "unit"}},
			)
		}()
	}
	wg.Wait()
	close(results)
	for err := range results {
		require.NoError(t, err)
	}
	var count int64
	require.NoError(t, db.Model(&types.UserEnterpriseProfile{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	require.NoError(t, db.Table("user_enterprise_profile_audits").Count(&count).Error)
	require.EqualValues(t, 1, count)
	rows, total, err := r.ListEnterpriseUsers(context.Background(), "unit", 0, 25)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "A", rows[0].XMName)
	down, err := os.ReadFile("../../../migrations/versioned/003058_user_enterprise_profiles.down.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(down)).Error)
	require.False(t, db.Migrator().HasTable("user_enterprise_profiles"))
	require.NoError(t, db.First(&u, "id = ?", u.ID).Error)
}
