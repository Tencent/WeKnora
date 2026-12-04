package repository

import (
	"context"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestEnterpriseProfileSyncAndRollback(t *testing.T) {
	r, db := sourceIDTestDB(t)
	up, err := os.ReadFile("../../../migrations/sqlite/003058_user_enterprise_profiles.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(up)).Error)
	user := types.User{
		ID:            uuid.NewString(),
		Username:      "legacy",
		Email:         "legacy@example.test",
		IsActive:      true,
		IsSystemAdmin: true,
	}
	require.NoError(t, db.Create(&user).Error)
	identity := types.ExternalIdentity{
		ID:         uuid.NewString(),
		Provider:   "sourceid",
		Issuer:     "issuer",
		Subject:    "subject",
		EmployeeNo: "001",
		UserID:     user.ID,
	}
	require.NoError(t, db.Create(&identity).Error)
	ctx := context.Background()
	claims := map[string]interface{}{
		"attributes": map[string]interface{}{"XM": "A", "RJXM": "B", "SZDW": "unit", "SZDWCODE": "001"},
	}
	require.Error(t, r.SyncEnterpriseProfile(ctx, "other-issuer", "subject", user.ID, claims))
	require.NoError(t, r.SyncEnterpriseProfile(ctx, "issuer", "subject", user.ID, claims))
	require.NoError(t, r.SyncEnterpriseProfile(ctx, "issuer", "subject", user.ID, claims))
	require.NoError(t, r.RecordEnterpriseProfileFailure(ctx, user.ID))
	require.NoError(t, r.RecordEnterpriseProfileFailure(ctx, user.ID))
	require.NoError(
		t,
		r.SyncEnterpriseProfile(
			ctx,
			"issuer",
			"subject",
			user.ID,
			map[string]interface{}{"attributes": map[string]interface{}{"XM": "C", "SZDW": nil, "SZDWCODE": ""}},
		),
	)
	var profile types.UserEnterpriseProfile
	require.NoError(t, db.First(&profile, "user_id = ?", user.ID).Error)
	require.Equal(t, "C", profile.XMName)
	require.Equal(t, "B", profile.RJName)
	require.Equal(t, "C", profile.RealName)
	require.Equal(t, "unit", profile.OrgUnitID)
	require.Equal(t, "001", profile.OrgUnitCode)
	var count int64
	require.NoError(t, db.Model(&types.UserEnterpriseProfile{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
	require.NoError(t, db.Table("user_enterprise_profile_audits").Count(&count).Error)
	require.EqualValues(t, 2, count)
	require.NoError(t, db.Table("user_enterprise_profile_sync_failures").Count(&count).Error)
	require.Zero(t, count)
	rows, total, err := r.ListEnterpriseUsers(ctx, "001", 0, 25)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, "001", rows[0].EmployeeNo)
	var after types.User
	require.NoError(t, db.First(&after, "id = ?", user.ID).Error)
	require.Equal(t, user.Email, after.Email)
	require.True(t, after.IsSystemAdmin)
	var binding types.ExternalIdentity
	require.NoError(t, db.First(&binding, "id = ?", identity.ID).Error)
	require.Equal(t, identity.UserID, binding.UserID)
	require.Equal(t, "001", binding.EmployeeNo)
	down, err := os.ReadFile("../../../migrations/sqlite/003058_user_enterprise_profiles.down.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(down)).Error)
	require.False(t, db.Migrator().HasTable("user_enterprise_profiles"))
	require.NoError(t, db.First(&after, "id = ?", user.ID).Error)
}
