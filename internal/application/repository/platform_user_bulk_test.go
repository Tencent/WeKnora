package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestPlatformUserBulkImportPreservesExistingIdentityAndGrants(t *testing.T) {
	r, db := sourceIDTestDB(t)
	ctx := context.Background()
	require.NoError(t, db.AutoMigrate(&types.TenantMember{}))
	require.NoError(
		t,
		r.CreateUser(
			ctx,
			&types.User{
				ID:            "admin",
				Username:      "admin",
				Email:         "admin@example.test",
				IsActive:      true,
				IsSystemAdmin: true,
			},
		),
	)
	require.NoError(t, db.Create(&types.Tenant{ID: 42, Name: "workspace", Status: "active"}).Error)
	row := types.PlatformUserImportRow{EmployeeNo: "001", Username: "employee", Email: "employee@example.test"}
	_, created, err := r.ImportPlatformEmployee(ctx, "issuer", "admin", row, 42, types.TenantRoleViewer, false)
	require.NoError(t, err)
	require.True(t, created)
	var count int64
	require.NoError(t, db.Model(&types.SourceIDEnrollment{}).Count(&count).Error)
	require.Zero(t, count)
	user, created, err := r.ImportPlatformEmployee(ctx, "issuer", "admin", row, 42, types.TenantRoleViewer, true)
	require.NoError(t, err)
	require.True(t, created)
	require.NotEmpty(t, user.PasswordHash)
	password := user.PasswordHash
	require.False(t, user.IsSystemAdmin)
	require.NotNil(t, user.Preferences.OidcOnlyLogin)
	require.True(t, *user.Preferences.OidcOnlyLogin)
	require.NoError(
		t,
		db.Model(&types.User{}).
			Where("id=?", user.ID).
			Updates(map[string]interface{}{"is_active": false, "is_system_admin": true}).
			Error,
	)
	row.Username = "replacement"
	row.Email = "replacement@example.test"
	repeated, created, err := r.ImportPlatformEmployee(ctx, "issuer", "admin", row, 42, types.TenantRoleAdmin, true)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, user.ID, repeated.ID)
	require.Equal(t, password, repeated.PasswordHash)
	require.Equal(t, "employee", repeated.Username)
	require.Equal(t, "employee@example.test", repeated.Email)
	require.False(t, repeated.IsActive)
	require.True(t, repeated.IsSystemAdmin)
	var member types.TenantMember
	require.NoError(t, db.Where("user_id=? AND tenant_id=?", user.ID, 42).First(&member).Error)
	require.Equal(t, types.TenantRoleViewer, member.Role)
	_, _, err = r.ImportPlatformEmployee(
		ctx,
		"issuer",
		"admin",
		types.PlatformUserImportRow{EmployeeNo: "002", Username: "new-employee", Email: "new@example.test"},
		999,
		types.TenantRoleViewer,
		true,
	)
	require.Error(t, err)
	require.NoError(t, db.Model(&types.User{}).Where("username=?", "new-employee").Count(&count).Error)
	require.Zero(t, count)
	_, _, err = r.ImportPlatformEmployee(
		ctx,
		"issuer",
		"employee",
		types.PlatformUserImportRow{EmployeeNo: "003", Username: "unauthorized", Email: "u@example.test"},
		0,
		"",
		true,
	)
	require.Error(t, err)
}
