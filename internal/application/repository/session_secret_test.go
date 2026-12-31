package repository

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/migrations"
)

// newSessionSecretTestRepo opens the backend with the table created by its
// real migration, and sessions "live", "other" and soft-deleted "deleted".
func newSessionSecretTestRepo(t *testing.T, backend string) (interfaces.SessionSecretRepository, *gorm.DB) {
	t.Helper()
	dialect := sqlite.Open(":memory:")
	migrationFS, migration := migrations.SQLiteFS, "sqlite/000058_session_secrets.up.sql"
	if backend == "postgres" {
		dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set WEKNORA_REPOSITORY_TEST_POSTGRES_DSN for PostgreSQL session secret tests")
		}
		admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
		require.NoError(t, err)
		schema := "session_secrets_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
		t.Cleanup(func() {
			require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
			adminSQL, _ := admin.DB()
			_ = adminSQL.Close()
		})
		separator := " "
		if strings.Contains(dsn, "://") {
			separator = "?"
			if strings.Contains(dsn, "?") {
				separator = "&"
			}
		}
		dialect = postgres.Open(dsn + separator + "search_path=" + schema)
		migrationFS, migration = migrations.VersionedFS, "versioned/000144_session_secrets.up.sql"
	}
	db, err := gorm.Open(dialect, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Tenant{}, &types.Session{}))
	require.NoError(t, db.Create(&[]types.Tenant{{ID: 1}, {ID: 2}}).Error)
	sql, err := migrationFS.ReadFile(migration)
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(sql)).Error)
	for _, id := range []string{"live", "deleted", "other"} {
		// Session.BeforeCreate assigns a fresh ID, so insert without hooks.
		require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).
			Create(&types.Session{ID: id, TenantID: 1, UserID: "alice"}).Error)
	}
	require.NoError(t, db.Delete(&types.Session{ID: "deleted"}).Error)
	return NewSessionSecretRepository(db), db
}

func secretRow(sessionID, name, value string, expiresAt *time.Time) *types.SessionSecret {
	return &types.SessionSecret{
		TenantID: 1, SessionID: sessionID, Name: name, SecretEncrypted: value, ExpiresAt: expiresAt,
	}
}

func secretNames(secrets []*types.SessionSecret) []string {
	names := make([]string, 0, len(secrets))
	for _, s := range secrets {
		names = append(names, s.Name)
	}
	return names
}

func TestSessionSecretRepositoryFindsOnlyLiveSecrets(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) { testSessionSecretFind(t, backend) })
	}
}

func testSessionSecretFind(t *testing.T, backend string) {
	ctx := context.Background()
	repo, _ := newSessionSecretTestRepo(t, backend)
	now := time.Now()
	past, future := now.Add(-time.Minute), now.Add(time.Hour)

	require.NoError(t, repo.Upsert(ctx, secretRow("live", "token", "v1", nil)))
	require.NoError(t, repo.Upsert(ctx, secretRow("live", "expired", "v", &past)))
	require.NoError(t, repo.Upsert(ctx, secretRow("live", "later", "v", &future)))
	require.NoError(t, repo.Upsert(ctx, secretRow("deleted", "token", "v", nil)))
	require.NoError(t, repo.Upsert(ctx, secretRow("missing", "token", "v", nil)))

	all, err := repo.Find(ctx, 1, "live", nil, now)
	require.NoError(t, err)
	require.Equal(t, []string{"later", "token"}, secretNames(all))

	otherTenant, err := repo.Find(ctx, 2, "live", nil, now)
	require.NoError(t, err)
	require.Empty(t, otherTenant, "a secret is read only for its session's workspace")

	some, err := repo.Find(ctx, 1, "live", []string{"token", "expired"}, now)
	require.NoError(t, err)
	require.Equal(t, []string{"token"}, secretNames(some))

	for _, session := range []string{"deleted", "missing", "other"} {
		got, err := repo.Find(ctx, 1, session, nil, now)
		require.NoError(t, err)
		require.Empty(t, got, session)
	}

	// Writing the same name again replaces the value and the expiry.
	require.NoError(t, repo.Upsert(ctx, secretRow("live", "token", "v2", &past)))
	got, err := repo.Find(ctx, 1, "live", []string{"token"}, now)
	require.NoError(t, err)
	require.Empty(t, got)
	require.NoError(t, repo.Upsert(ctx, secretRow("live", "token", "v3", nil)))
	got, err = repo.Find(ctx, 1, "live", []string{"token"}, now)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, "v3", got[0].SecretEncrypted)

	deleted, err := repo.Delete(ctx, "live", "token")
	require.NoError(t, err)
	require.True(t, deleted)
	deleted, err = repo.Delete(ctx, "live", "token")
	require.NoError(t, err)
	require.False(t, deleted)
}

func TestSessionSecretRepositoryPurgeRemovesExpiredAndOrphanedRows(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) { testSessionSecretPurge(t, backend) })
	}
}

func testSessionSecretPurge(t *testing.T, backend string) {
	ctx := context.Background()
	repo, db := newSessionSecretTestRepo(t, backend)
	now := time.Now()
	past, future := now.Add(-time.Minute), now.Add(time.Hour)

	require.NoError(t, repo.Upsert(ctx, secretRow("live", "keep", "v", nil)))
	require.NoError(t, repo.Upsert(ctx, secretRow("live", "keep_until_later", "v", &future)))
	require.NoError(t, repo.Upsert(ctx, secretRow("live", "expired", "v", &past)))
	require.NoError(t, repo.Upsert(ctx, secretRow("deleted", "token", "v", nil)))
	require.NoError(t, repo.Upsert(ctx, secretRow("missing", "token", "v", nil)))

	// Sessions can outlive their workspace or have no owner on legacy rows.
	sessionID, name := uuid.NewString(), strings.Repeat("x", 64)
	orphans := []struct {
		id       string
		tenantID uint64
		owner    any
	}{
		{sessionID, 2, "alice"},
		{"missing-workspace", 3, "alice"},
		{"empty-owner", 1, ""},
		{"null-owner", 1, nil},
	}
	for _, s := range orphans {
		require.NoError(t, db.Table("sessions").Create(map[string]any{
			"id": s.id, "tenant_id": s.tenantID, "user_id": s.owner,
		}).Error)
		row := secretRow(s.id, name, "v", nil)
		row.TenantID = s.tenantID
		require.NoError(t, repo.Upsert(ctx, row))
	}
	before, err := repo.Find(ctx, 2, sessionID, nil, now)
	require.NoError(t, err)
	require.Len(t, before, 1)
	require.NoError(t, db.Delete(&types.Tenant{ID: 2}).Error)
	for _, s := range orphans {
		got, err := repo.Find(ctx, s.tenantID, s.id, []string{name}, now)
		require.NoError(t, err)
		require.Empty(t, got, s.id)
	}

	purged, err := repo.Purge(ctx, now)
	require.NoError(t, err)
	require.EqualValues(t, 3+len(orphans), purged)

	var left []*types.SessionSecret
	require.NoError(t, db.Order("name ASC").Find(&left).Error)
	require.Equal(t, []string{"keep", "keep_until_later"}, secretNames(left))
}
