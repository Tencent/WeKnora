package database

import (
	"database/sql"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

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

func TestWithRetrieverMigrationsTable(t *testing.T) {
	dsn, err := withRetrieverMigrationsTable(
		"postgres://u:p@db:5432/chunks?sslmode=disable&options=-c%20app.skip_embedding%3Dtrue")
	require.NoError(t, err)
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, retrieverSchemaMigrationsTable, parsed.Query().Get("x-migrations-table"))
	require.Contains(t, parsed.Query().Get("options"), "app.skip_embedding=true")

	_, err = withRetrieverMigrationsTable("sqlite3://unused")
	require.ErrorContains(t, err, "require a postgres DSN")
}

func TestRetrieverMigrationsUseSeparateVersionTable(t *testing.T) {
	// The retriever source is embedded and independent of the business set.
	retriever, err := fs.Sub(migrations.RetrieverFS, "retriever")
	require.NoError(t, err)
	entries, err := fs.ReadDir(retriever, ".")
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	for _, entry := range entries {
		require.Contains(t, entry.Name(), "_")
	}
}

// TestRunRetrieverMigrationsAgainstParadeDB exercises the retrieval-only
// migration set on a real PostgreSQL. DSN-gated so CI without a disposable
// ParadeDB instance keeps skipping it.
func TestRunRetrieverMigrationsAgainstParadeDB(t *testing.T) {
	dsn := os.Getenv("WEKNORA_RETRIEVER_TEST_PARADEDB_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_RETRIEVER_TEST_PARADEDB_DSN to a disposable PG database")
	}
	require.NoError(t, RunRetrieverMigrations(dsn))
	// Idempotent: a second run is ErrNoChange internally and must not dirty
	// the retriever version table.
	require.NoError(t, RunRetrieverMigrations(dsn))

	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	q := parsed.Query()
	q.Del("x-migrations-table")
	parsed.RawQuery = q.Encode()
	plainDSN := parsed.String()
	rawDB, err := sql.Open("postgres", plainDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = rawDB.Close() })
	var version uint
	require.NoError(t, rawDB.QueryRow(
		"SELECT version FROM retriever_schema_migrations").Scan(&version))
	require.Equal(t, uint(1), version)
	var dirty bool
	require.NoError(t, rawDB.QueryRow(
		"SELECT dirty FROM retriever_schema_migrations").Scan(&dirty))
	require.False(t, dirty)
	var indexdef string
	require.NoError(t, rawDB.QueryRow(
		"SELECT indexdef FROM pg_indexes WHERE indexname = 'embeddings_search_idx'").Scan(&indexdef))
	require.Contains(t, indexdef, "USING bm25")
	var businessTable int
	err = rawDB.QueryRow("SELECT 1 FROM schema_migrations LIMIT 1").Scan(&businessTable)
	require.Error(t, err, "retriever migrations must not create the business version table")

	// The same database can also host the business schema (skip_embedding=true)
	// without either version table clobbering the other.
	chunkDSN := BuildPostgresURL("quanjuxiao", os.Getenv("WEKNORA_RETRIEVER_TEST_PG_PASSWORD"),
		parsed.Hostname(), parsed.Port(), strings.TrimPrefix(parsed.Path, "/"), "disable", "true")
	if os.Getenv("WEKNORA_RETRIEVER_TEST_PG_PASSWORD") != "" {
		require.NoError(t, RunWorkspaceStoreMigrations(chunkDSN))
		var retrieverVersion, businessVersion uint
		require.NoError(t, rawDB.QueryRow(
			"SELECT version FROM retriever_schema_migrations").Scan(&retrieverVersion))
		require.NoError(t, rawDB.QueryRow(
			"SELECT version FROM schema_migrations").Scan(&businessVersion))
		require.Equal(t, uint(1), retrieverVersion)
		require.Equal(t, uint(latestEmbeddedMigrationVersion(t, migrations.VersionedFS, "versioned")),
			businessVersion)
	}
}
