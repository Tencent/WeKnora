package repository

import (
	"context"
	"sync"
	"testing"

	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestPlatformUserBulkImportPreservesExistingIdentityAndGrants(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { r, db := sourceIDTestDB(t); verifyPlatformBulkImport(t, r, db) })
	t.Run("postgres", func(t *testing.T) {
		db := sourceIDPostgresDB(t)
		verifyPlatformBulkImport(t, &userRepository{db: db}, db)
	})
}

func verifyPlatformBulkImport(t *testing.T, r *userRepository, db *gorm.DB) {
	t.Helper()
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

func TestPlatformUserConcurrentEmployeeImportPostgres(t *testing.T) {
	db := sourceIDPostgresDB(t)
	r := &userRepository{db: db}
	ctx := context.Background()
	require.NoError(
		t,
		r.CreateUser(
			ctx,
			&types.User{
				ID:            "import-admin",
				Username:      "import-admin",
				Email:         "import-admin@example.test",
				IsActive:      true,
				IsSystemAdmin: true,
			},
		),
	)
	type outcome struct {
		user *types.User
		err  error
	}
	results := make(chan outcome, 8)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			user, _, err := r.ImportPlatformEmployee(
				ctx,
				"issuer",
				"import-admin",
				types.PlatformUserImportRow{
					EmployeeNo: "CONCURRENT",
					Username:   "concurrent",
					Email:      "concurrent@example.test",
				},
				0,
				"",
				true,
			)
			results <- outcome{user, err}
		}()
	}
	wg.Wait()
	close(results)
	id := ""
	for result := range results {
		require.NoError(t, result.err)
		require.NotNil(t, result.user)
		if id == "" {
			id = result.user.ID
		}
		require.Equal(t, id, result.user.ID)
	}
	var count int64
	require.NoError(
		t,
		db.Model(&types.SourceIDEnrollment{}).
			Where("issuer=? AND employee_no=?", "issuer", "CONCURRENT").
			Count(&count).
			Error,
	)
	require.EqualValues(t, 1, count)
	require.NoError(t, db.Model(&types.User{}).Where("username=?", "concurrent").Count(&count).Error)
	require.EqualValues(t, 1, count)
}
