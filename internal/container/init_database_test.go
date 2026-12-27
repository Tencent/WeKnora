package container

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/database"
	"github.com/stretchr/testify/require"
)

func TestInitDatabaseSQLiteRWPoolAndCleanup(t *testing.T) {
	// Run from an empty working directory to prove embedded migrations work
	// without ./migrations on disk.
	t.Chdir(t.TempDir())

	dbPath := filepath.Join(t.TempDir(), "App Support", "weknora.db")
	t.Setenv("DB_DRIVER", "sqlite")
	t.Setenv("DB_PATH", dbPath)
	t.Setenv("AUTO_MIGRATE", "true")
	t.Setenv("AUTO_RECOVER_DIRTY", "true")
	t.Setenv("ALLOW_MIGRATION_FAILURE", "")

	db, err := initDatabase(nil)
	require.NoError(t, err)

	pool, ok := db.ConnPool.(*database.SQLiteRWPool)
	require.True(t, ok, "initDatabase(sqlite) must attach *database.SQLiteRWPool")
	require.NotNil(t, pool.WriteDB())
	require.NotNil(t, pool.ReadDB())
	require.NoError(t, pool.WriteDB().Ping())
	require.NoError(t, pool.ReadDB().Ping())

	cleaner := NewResourceCleaner()
	registerDatabaseCleanup(db, cleaner)
	require.Empty(t, cleaner.Cleanup(context.Background()))

	require.Error(t, pool.WriteDB().Ping(), "write pool must be closed by ResourceCleaner")
	require.Error(t, pool.ReadDB().Ping(), "read pool must be closed by ResourceCleaner")
}

func TestInitDatabaseMigrationFailFastAndOverrides(t *testing.T) {
	t.Chdir(t.TempDir())

	seedDirtySQLiteDB := func(t *testing.T) string {
		t.Helper()
		dbPath := filepath.Join(t.TempDir(), "dirty.db")
		sqlDB, err := sql.Open("sqlite3", dbPath)
		require.NoError(t, err)
		t.Cleanup(func() { _ = sqlDB.Close() })
		_, err = sqlDB.Exec("CREATE TABLE schema_migrations (version uint64, dirty bool)")
		require.NoError(t, err)
		_, err = sqlDB.Exec("INSERT INTO schema_migrations (version, dirty) VALUES (999, 1)")
		require.NoError(t, err)
		require.NoError(t, sqlDB.Close())
		return dbPath
	}

	t.Run("fails fast by default on dirty migration", func(t *testing.T) {
		dbPath := seedDirtySQLiteDB(t)
		t.Setenv("DB_DRIVER", "sqlite")
		t.Setenv("DB_PATH", dbPath)
		t.Setenv("AUTO_MIGRATE", "true")
		t.Setenv("AUTO_RECOVER_DIRTY", "false")
		t.Setenv("ALLOW_MIGRATION_FAILURE", "")

		db, err := initDatabase(nil)
		require.Error(t, err)
		require.Nil(t, db)
		require.Contains(t, err.Error(), "database migration failed")
		require.NotEmpty(t, database.CachedMigrationError())
	})

	t.Run("explicit ALLOW_MIGRATION_FAILURE=true allows degraded startup", func(t *testing.T) {
		dbPath := seedDirtySQLiteDB(t)
		t.Setenv("DB_DRIVER", "sqlite")
		t.Setenv("DB_PATH", dbPath)
		t.Setenv("AUTO_MIGRATE", "true")
		t.Setenv("AUTO_RECOVER_DIRTY", "false")
		t.Setenv("ALLOW_MIGRATION_FAILURE", "true")

		db, err := initDatabase(nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = database.CloseDB(db) })
		require.NotEmpty(t, database.CachedMigrationError())
	})

	t.Run("AUTO_MIGRATE=false skips migrations cleanly", func(t *testing.T) {
		dbPath := seedDirtySQLiteDB(t)
		t.Setenv("DB_DRIVER", "sqlite")
		t.Setenv("DB_PATH", dbPath)
		t.Setenv("AUTO_MIGRATE", "false")
		t.Setenv("ALLOW_MIGRATION_FAILURE", "")
		require.NoError(t, os.MkdirAll(filepath.Dir(dbPath), 0o755))

		db, err := initDatabase(nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = database.CloseDB(db) })
	})

	for _, memPath := range []string{":memory:", "file:?mode=memory&cache=shared"} {
		t.Run("in-memory "+memPath+" with AUTO_MIGRATE=true migrates live handle", func(t *testing.T) {
			t.Setenv("DB_DRIVER", "sqlite")
			t.Setenv("DB_PATH", memPath)
			t.Setenv("AUTO_MIGRATE", "true")
			t.Setenv("ALLOW_MIGRATION_FAILURE", "")

			db, err := initDatabase(nil)
			require.NoError(t, err)

			var count int64
			require.NoError(t, db.Raw("SELECT COUNT(*) FROM sessions").Scan(&count).Error)
			require.Zero(t, count)

			cleaner := NewResourceCleaner()
			registerDatabaseCleanup(db, cleaner)
			require.Empty(t, cleaner.Cleanup(context.Background()))
		})
	}
}
