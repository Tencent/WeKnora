package service

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestPlatformUserOAPasswordResetIsDenied(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "accounts.db")), &gorm.Config{})
	require.NoError(t, err)
	connection, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, connection.Close()) })
	require.NoError(t, db.AutoMigrate(&types.User{}, &types.ExternalIdentity{}, &types.AuthToken{}))
	repo := repository.NewUserRepository(db)
	u := &types.User{
		ID:           "employee",
		Username:     "employee",
		Email:        "employee@example.test",
		PasswordHash: "original-hash",
		IsActive:     true,
	}
	require.NoError(t, repo.CreateUser(context.Background(), u))
	require.NoError(
		t,
		db.Create(
			&types.ExternalIdentity{
				ID:         "bound",
				Provider:   "sourceid",
				Issuer:     "issuer",
				Subject:    "subject",
				EmployeeNo: "001",
				UserID:     u.ID,
			},
		).Error,
	)
	svc := &userService{userRepo: repo, tokenRepo: repository.NewAuthTokenRepository(db)}
	require.ErrorIs(
		t,
		svc.AdminResetPassword(context.Background(), u.ID, "Test-password-2026!"),
		ErrExternalAccountPassword,
	)
	stored, err := repo.GetUserByID(context.Background(), u.ID)
	require.NoError(t, err)
	require.Equal(t, "original-hash", stored.PasswordHash)
}
