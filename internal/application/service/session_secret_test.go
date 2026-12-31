package service

import (
	"context"
	stderrors "errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

const sessionSecretTestKey = "0123456789abcdef0123456789abcdef"

// newSessionSecretTestService returns the service over a SQLite database with
// sessions "s1" (live) and "gone" (soft-deleted).
func newSessionSecretTestService(t *testing.T) (*SessionSecretService, *gorm.DB) {
	t.Helper()
	t.Setenv("SYSTEM_AES_KEY", sessionSecretTestKey)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.Tenant{}, &types.Session{}, &types.SessionSecret{}))
	require.NoError(t, db.Create(&[]types.Tenant{{ID: 7}, {ID: 8}}).Error)
	for _, id := range []string{"s1", "gone"} {
		require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).
			Create(&types.Session{ID: id, TenantID: 7, UserID: "alice"}).Error)
	}
	require.NoError(t, db.Delete(&types.Session{ID: "gone"}).Error)
	return NewSessionSecretService(repository.NewSessionSecretRepository(db)), db
}

func appErrorCode(t *testing.T, err error) int {
	t.Helper()
	var appErr *apperrors.AppError
	require.True(t, stderrors.As(err, &appErr), "want an AppError, got %v", err)
	return appErr.HTTPCode
}

func TestSessionSecretServiceStoresCiphertextAndResolvesPlaintext(t *testing.T) {
	ctx := context.Background()
	svc, db := newSessionSecretTestService(t)
	// A value that already looks like ciphertext must be encrypted again, or
	// the caller could have any stored ciphertext decrypted for them.
	const value = utils.EncPrefix + "looks-encrypted"
	require.NoError(t, svc.Set(ctx, 7, "s1", "scope_token", value, nil))

	var stored types.SessionSecret
	require.NoError(t, db.First(&stored, "session_id = ? AND name = ?", "s1", "scope_token").Error)
	require.NotEqual(t, value, stored.SecretEncrypted)
	require.True(t, strings.HasPrefix(stored.SecretEncrypted, utils.EncPrefix))
	require.NotContains(t, stored.SecretEncrypted, "looks-encrypted")
	require.EqualValues(t, 7, stored.TenantID)

	// A row without the encryption envelope must never supply a value.
	require.NoError(t, db.Create(&types.SessionSecret{
		TenantID: 7, SessionID: "s1", Name: "plaintext", SecretEncrypted: "invalid",
	}).Error)
	got, err := svc.SessionSecrets(ctx, 7, "s1", []string{"scope_token", "unset", "plaintext"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"scope_token": value}, got)
	foreign, err := svc.SessionSecrets(ctx, 8, "s1", []string{"scope_token"})
	require.NoError(t, err)
	require.Empty(t, foreign, "another workspace's MCP service reads nothing")

	listed, err := svc.List(ctx, 7, "s1")
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.True(t, listed["scope_token"].Configured)
	require.False(t, listed["scope_token"].UpdatedAt.IsZero())
}

func TestSessionSecretServiceKeyRotationHidesUnreadableSecretsUntilReplaced(t *testing.T) {
	ctx := t.Context()
	svc, _ := newSessionSecretTestService(t)
	require.NoError(t, svc.Set(ctx, 7, "s1", "token", "old", nil))

	t.Setenv("SYSTEM_AES_KEY", "fedcba9876543210fedcba9876543210")
	require.NoError(t, svc.Set(ctx, 7, "s1", "other", "valid", nil))
	listed, err := svc.List(ctx, 7, "s1")
	require.NoError(t, err)
	require.NotContains(t, listed, "token")
	require.True(t, listed["other"].Configured)
	values, err := svc.SessionSecrets(ctx, 7, "s1", []string{"token", "other"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"other": "valid"}, values)

	require.NoError(t, svc.Set(ctx, 7, "s1", "token", "new", nil))
	listed, err = svc.List(ctx, 7, "s1")
	require.NoError(t, err)
	require.True(t, listed["token"].Configured)
	values, err = svc.SessionSecrets(ctx, 7, "s1", []string{"token"})
	require.NoError(t, err)
	require.Equal(t, "new", values["token"])
}

func TestSessionSecretServiceIgnoresExpiredAndDeletedSessions(t *testing.T) {
	ctx := context.Background()
	svc, _ := newSessionSecretTestService(t)
	now := time.Now()
	svc.now = func() time.Time { return now }
	soon := now.Add(time.Minute)
	require.NoError(t, svc.Set(ctx, 7, "s1", "short", "v", &soon))
	require.NoError(t, svc.Set(ctx, 7, "gone", "token", "v", nil))

	got, err := svc.SessionSecrets(ctx, 7, "s1", []string{"short"})
	require.NoError(t, err)
	require.Equal(t, "v", got["short"])

	svc.now = func() time.Time { return soon.Add(time.Second) }
	got, err = svc.SessionSecrets(ctx, 7, "s1", []string{"short"})
	require.NoError(t, err)
	require.Empty(t, got, "an expired secret reads as unset")
	listed, err := svc.List(ctx, 7, "s1")
	require.NoError(t, err)
	require.Empty(t, listed)

	got, err = svc.SessionSecrets(ctx, 7, "gone", []string{"token"})
	require.NoError(t, err)
	require.Empty(t, got, "a deleted session's secret reads as unset")
}

func TestSessionSecretServiceValidatesInput(t *testing.T) {
	ctx := context.Background()
	svc, _ := newSessionSecretTestService(t)
	past := time.Now().Add(-time.Second)
	for name, tc := range map[string]struct {
		name, value string
		expiresAt   *time.Time
	}{
		"uppercase name":  {name: "Token", value: "v"},
		"dash in name":    {name: "scope-token", value: "v"},
		"long name":       {name: strings.Repeat("a", 65), value: "v"},
		"empty value":     {name: "token", value: ""},
		"oversized value": {name: "token", value: strings.Repeat("a", types.SessionSecretMaxBytes+1)},
		"CRLF in value":   {name: "token", value: "a\r\nX-Injected: 1"},
		"tab in value":    {name: "token", value: "a\tb"},
		"NUL in value":    {name: "token", value: "a\x00b"},
		"past expires_at": {name: "token", value: "v", expiresAt: &past},
	} {
		t.Run(name, func(t *testing.T) {
			err := svc.Set(ctx, 7, "s1", tc.name, tc.value, tc.expiresAt)
			require.Equal(t, http.StatusBadRequest, appErrorCode(t, err))
		})
	}
	longest := strings.Repeat("x", types.SessionSecretMaxBytes)
	require.NoError(t, svc.Set(ctx, 7, "s1", strings.Repeat("a", 64), longest, nil))
}

func TestSessionSecretServiceRefusesWithoutEncryptionKey(t *testing.T) {
	svc, db := newSessionSecretTestService(t)
	t.Setenv("SYSTEM_AES_KEY", "")
	require.False(t, SessionSecretsAvailable())
	err := svc.Set(context.Background(), 7, "s1", "token", "v", nil)
	require.Equal(t, http.StatusServiceUnavailable, appErrorCode(t, err))
	var count int64
	require.NoError(t, db.Model(&types.SessionSecret{}).Count(&count).Error)
	require.Zero(t, count, "nothing may be stored in plaintext")
}

func TestSessionSecretRetentionRunnerPurgesExpiredAndOrphanedSecrets(t *testing.T) {
	ctx := context.Background()
	svc, db := newSessionSecretTestService(t)
	now := time.Now()
	svc.now = func() time.Time { return now }
	soon := now.Add(time.Minute)
	require.NoError(t, svc.Set(ctx, 7, "s1", "keep", "v", nil))
	require.NoError(t, svc.Set(ctx, 7, "s1", "short", "v", &soon))
	require.NoError(t, svc.Set(ctx, 7, "gone", "token", "v", nil))
	svc.now = func() time.Time { return soon.Add(time.Second) }

	runner := NewSessionSecretRetentionRunner(svc)
	runner.startupDelay = time.Millisecond
	runner.Start()
	t.Cleanup(func() { runner.StopWithin(time.Second) })
	require.Eventually(t, func() bool {
		var count int64
		require.NoError(t, db.Model(&types.SessionSecret{}).Count(&count).Error)
		return count == 1
	}, 5*time.Second, 10*time.Millisecond)

	var left types.SessionSecret
	require.NoError(t, db.First(&left).Error)
	require.Equal(t, "keep", left.Name)
}

func TestSessionSecretRetentionRunnerStopsWithoutStart(_ *testing.T) {
	runner := NewSessionSecretRetentionRunner(nil)
	runner.Start()
	runner.StopWithin(time.Second)
}
