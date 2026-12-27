package database

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/migrations"
	"github.com/stretchr/testify/require"
)

func mkdirAll(dir string) error {
	return os.MkdirAll(dir, 0o755)
}

func TestEmbeddedMigrationsAndGetMigrationVersionFromArbitraryWorkDir(t *testing.T) {
	// Change working directory to an empty temp dir with no migrations/ folder.
	workDir := t.TempDir()
	chdirAndRestore(t, workDir)

	dbPath := filepath.Join(t.TempDir(), "Application Support", "WeKnora Lite", "weknora.db")
	require.NoError(t, os.MkdirAll(filepath.Dir(dbPath), 0o755))

	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{
		SQLiteDBPath: dbPath,
	}))

	t.Setenv("DB_DRIVER", DialectSQLite)
	t.Setenv("DB_PATH", dbPath)

	ver, dirty, err := GetMigrationVersion()
	require.NoError(t, err)
	require.False(t, dirty)
	require.Equal(t, uint(latestEmbeddedMigrationVersion(t, migrations.SQLiteFS, "sqlite")), ver)
}

func stageSQLiteMigrationsUpTo(t *testing.T, maxVersion int) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "sqlite_staged")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	entries, err := fs.ReadDir(migrations.SQLiteFS, "sqlite")
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			continue
		}
		ver, err := strconv.Atoi(prefix)
		if err != nil || ver > maxVersion {
			continue
		}
		data, err := fs.ReadFile(migrations.SQLiteFS, "sqlite/"+entry.Name())
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, entry.Name()), data, 0o600))
	}
	return dir
}

func TestGetMigrationVersionRejectsUnsupportedDriver(t *testing.T) {
	t.Setenv("DB_DRIVER", "mysql")
	_, _, err := GetMigrationVersion()
	require.Error(t, err)
	require.Contains(t, err.Error(), "unsupported database driver")
}

func TestParsePostgresMigrateConfigMatchesNativeLockAndOptions(t *testing.T) {
	dsn := "postgres://user:pass@127.0.0.1:5432/weknora?sslmode=disable" +
		"&options=-c+app.skip_embedding%3Dtrue" +
		"&x-migrations-table=custom_migrations" +
		"&x-statement-timeout=15000" +
		"&x-multi-statement=true" +
		"&x-multi-statement-max-size=2048"

	connDSN, cfg, err := parsePostgresMigrateConfig(dsn)
	require.NoError(t, err)
	// Must retain leading "/" from purl.Path to match golang-migrate's native
	// postgres.Open advisory lock ID hash (used by scripts/migrate.sh).
	require.Equal(t, "/weknora", cfg.DatabaseName)
	require.Equal(t, "custom_migrations", cfg.MigrationsTable)
	require.Equal(t, 15*time.Second, cfg.StatementTimeout)
	require.True(t, cfg.MultiStatementEnabled)
	require.Equal(t, 2048, cfg.MultiStatementMaxSize)
	require.NotContains(t, connDSN, "x-migrations-table")
	require.NotContains(t, connDSN, "x-statement-timeout")
	require.Contains(t, connDSN, "skip_embedding")
}
