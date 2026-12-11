package database

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	sqlite3migrate "github.com/golang-migrate/migrate/v4/database/sqlite3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

const (
	kbMembersSQLiteBaseVersion     = 57
	kbMembersSQLiteVersion         = 58
	kbMembersPostgresMigrationName = "000144_kb_members"
)

// TestSQLiteKBMembersMigrationRoundTrip upgrades a real main schema from the
// version before kb_members, verifies the visibility column default and the
// partial unique index semantics, then proves down/up keeps existing rows.
func TestSQLiteKBMembersMigrationRoundTrip(t *testing.T) {
	root := sqliteRepoRoot(t)
	legacyRoot := copySQLiteMigrationsExcept(t, root, kbMembersSQLiteVersion)
	dbPath := filepath.Join(t.TempDir(), "kb-members.db")
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{
		SQLiteDBPath:  dbPath,
		MigrationsDir: filepath.Join(legacyRoot, "migrations", "sqlite"),
	}))
	db := openSQLiteDB(t, dbPath)
	version, dirty := sqliteMigrationState(t, db)
	require.Equal(t, kbMembersSQLiteBaseVersion, version)
	require.False(t, dirty)
	_, err := db.Exec(`INSERT INTO knowledge_bases
		(id, name, tenant_id, embedding_model_id, summary_model_id)
		VALUES ('kb-members-sentinel', 'preserved', 7, 'emb', 'sum')`)
	require.NoError(t, err)

	// Add the new migration files, then migrate 56 -> 57.
	copyKBMembersMigrationFiles(t, root, filepath.Join(legacyRoot, "migrations", "sqlite"))
	require.True(t, sqliteColumnExists(t, db, "knowledge_bases", "visibility") == false)
	m := newSQLiteMigrate(t, db, filepath.Join(legacyRoot, "migrations", "sqlite"))
	require.NoError(t, m.Migrate(kbMembersSQLiteVersion))
	version, dirty = sqliteMigrationState(t, db)
	require.Equal(t, kbMembersSQLiteVersion, version)
	require.False(t, dirty)

	assertKBMembersSchema(t, db)
	assertKBMembersVisibilitySemantics(t, db)
	assertKBMembersMemberSemantics(t, db)

	// Down: drop kb_members and the visibility column, keep KB rows.
	require.NoError(t, m.Migrate(kbMembersSQLiteBaseVersion))
	version, dirty = sqliteMigrationState(t, db)
	require.Equal(t, kbMembersSQLiteBaseVersion, version)
	require.False(t, dirty)
	require.False(t, sqliteTableExists(t, db, "kb_members"))
	require.False(t, sqliteColumnExists(t, db, "knowledge_bases", "visibility"))
	var name string
	require.NoError(t, db.QueryRow(
		"SELECT name FROM knowledge_bases WHERE id = 'kb-members-sentinel'").Scan(&name))
	require.Equal(t, "preserved", name, "down migration keeps existing KB rows")

	// Up again: fresh column defaults to tenant, member table is empty.
	require.NoError(t, m.Migrate(kbMembersSQLiteVersion))
	assertKBMembersSchema(t, db)
	var visibility string
	require.NoError(t, db.QueryRow(
		"SELECT visibility FROM knowledge_bases WHERE id = 'kb-members-sentinel'").Scan(&visibility))
	require.Equal(t, "tenant", visibility)
	var members int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM kb_members").Scan(&members))
	require.Zero(t, members, "up creates an empty kb_members table")
}

// TestPostgresKBMembersMigrationRoundTrip runs the versioned 000144 SQL against
// an isolated PostgreSQL schema. Skipped unless a disposable DSN is provided.
func TestPostgresKBMembersMigrationRoundTrip(t *testing.T) {
	dsn := os.Getenv("WEKNORA_MIGRATION_TEST_POSTGRES_DSN")
	if dsn == "" {
		dsn = os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
	}
	if dsn == "" {
		t.Skip("set an isolated WEKNORA_MIGRATION_TEST_POSTGRES_DSN or WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
	}
	root := sqliteRepoRoot(t)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	schema := "kb_members_migration_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = db.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, dropErr := db.Exec("DROP SCHEMA " + schema + " CASCADE")
		require.NoError(t, dropErr)
		require.NoError(t, db.Close())
	})
	_, err = db.Exec("SET search_path TO " + schema)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE knowledge_bases (
		id VARCHAR(36) PRIMARY KEY, name VARCHAR(255), tenant_id BIGINT NOT NULL)`)
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO knowledge_bases (id, name, tenant_id) VALUES ('kb-pg-sentinel', 'preserved', 7)")
	require.NoError(t, err)

	up := readKBMembersMigrationSQL(t, root, "versioned", kbMembersPostgresMigrationName+".up.sql")
	down := readKBMembersMigrationSQL(t, root, "versioned", kbMembersPostgresMigrationName+".down.sql")
	_, err = db.Exec(up)
	require.NoError(t, err)
	assertPostgresKBMembersSchema(t, db)
	assertPostgresKBMembersVisibilitySemantics(t, db)
	assertPostgresKBMembersMemberSemantics(t, db)

	_, err = db.Exec(down)
	require.NoError(t, err)
	require.False(t, postgresTableExists(t, db, "kb_members"))
	require.False(t, postgresColumnExists(t, db, "knowledge_bases", "visibility"))
	var name string
	require.NoError(t, db.QueryRow("SELECT name FROM knowledge_bases WHERE id = 'kb-pg-sentinel'").Scan(&name))
	require.Equal(t, "preserved", name)

	_, err = db.Exec(up)
	require.NoError(t, err)
	assertPostgresKBMembersSchema(t, db)
	var visibility string
	require.NoError(t, db.QueryRow("SELECT visibility FROM knowledge_bases WHERE id = 'kb-pg-sentinel'").Scan(&visibility)) //nolint:lll
	require.Equal(t, "tenant", visibility)
	var members int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM kb_members").Scan(&members))
	require.Zero(t, members)
}

func assertKBMembersSchema(t *testing.T, db *sql.DB) {
	t.Helper()
	require.True(t, sqliteTableExists(t, db, "kb_members"))
	require.True(t, sqliteColumnExists(t, db, "knowledge_bases", "visibility"))
	for _, index := range []string{
		"idx_kb_members_subject_unique",
		"idx_kb_members_tenant_subject",
		"idx_kb_members_kb_role",
	} {
		require.True(t, sqliteIndexExists(t, db, index), "missing index %s", index)
	}
}

func assertKBMembersVisibilitySemantics(t *testing.T, db *sql.DB) {
	t.Helper()
	var visibility string
	require.NoError(t, db.QueryRow(
		"SELECT visibility FROM knowledge_bases WHERE id = 'kb-members-sentinel'").Scan(&visibility))
	require.Equal(t, "tenant", visibility, "existing rows backfill to the tenant default")
	_, err := db.Exec("UPDATE knowledge_bases SET visibility = 'members' WHERE id = 'kb-members-sentinel'")
	require.NoError(t, err)
	_, err = db.Exec("UPDATE knowledge_bases SET visibility = 'secret' WHERE id = 'kb-members-sentinel'")
	require.Error(t, err, "CHECK constraint rejects unknown visibilities")
	_, err = db.Exec("UPDATE knowledge_bases SET visibility = NULL WHERE id = 'kb-members-sentinel'")
	require.Error(t, err, "visibility is NOT NULL")
}

func assertKBMembersMemberSemantics(t *testing.T, db *sql.DB) {
	t.Helper()
	const insert = `INSERT INTO kb_members (tenant_id, kb_id, subject_type, subject_id, role, created_by)
		VALUES ($1, $2, 'user', $3, $4, $5)`
	_, err := db.Exec(insert, 7, "kb-members-sentinel", "user-1", "viewer", "owner")
	require.NoError(t, err)
	var createdBy string
	var createdAt sql.NullString
	require.NoError(t, db.QueryRow(
		"SELECT created_by, created_at FROM kb_members WHERE subject_id = 'user-1'",
	).Scan(&createdBy, &createdAt))
	require.Equal(t, "owner", createdBy)
	require.True(t, createdAt.Valid, "created_at has a default")

	_, err = db.Exec(insert, 7, "kb-members-sentinel", "user-1", "editor", "owner")
	require.Error(t, err, "one active membership per (kb, subject)")

	// Soft delete then re-add inserts a new row; the historical row survives.
	_, err = db.Exec("UPDATE kb_members SET deleted_at = CURRENT_TIMESTAMP WHERE subject_id = 'user-1'")
	require.NoError(t, err)
	_, err = db.Exec(insert, 7, "kb-members-sentinel", "user-1", "editor", "owner")
	require.NoError(t, err)
	var total, active int
	require.NoError(t, db.QueryRow(
		"SELECT COUNT(*), SUM(CASE WHEN deleted_at IS NULL THEN 1 ELSE 0 END) FROM kb_members WHERE subject_id = 'user-1'", //nolint:lll
	).Scan(&total, &active))
	require.Equal(t, 2, total)
	require.Equal(t, 1, active)

	// Another subject is independent of the first one.
	_, err = db.Exec(insert, 7, "kb-members-sentinel", "user-2", "admin", "owner")
	require.NoError(t, err)
}

func assertPostgresKBMembersSchema(t *testing.T, db *sql.DB) {
	t.Helper()
	require.True(t, postgresTableExists(t, db, "kb_members"))
	require.True(t, postgresColumnExists(t, db, "knowledge_bases", "visibility"))
	for _, index := range []string{
		"idx_kb_members_subject_unique",
		"idx_kb_members_tenant_subject",
		"idx_kb_members_kb_role",
	} {
		require.True(t, postgresIndexExists(t, db, index), "missing index %s", index)
	}
}

func assertPostgresKBMembersVisibilitySemantics(t *testing.T, db *sql.DB) {
	t.Helper()
	var visibility string
	require.NoError(t, db.QueryRow(
		"SELECT visibility FROM knowledge_bases WHERE id = 'kb-pg-sentinel'").Scan(&visibility))
	require.Equal(t, "tenant", visibility, "existing rows backfill to the tenant default")
	_, err := db.Exec("UPDATE knowledge_bases SET visibility = 'members' WHERE id = 'kb-pg-sentinel'")
	require.NoError(t, err)
	_, err = db.Exec("UPDATE knowledge_bases SET visibility = 'secret' WHERE id = 'kb-pg-sentinel'")
	require.Error(t, err, "CHECK constraint rejects unknown visibilities")
}

func assertPostgresKBMembersMemberSemantics(t *testing.T, db *sql.DB) {
	t.Helper()
	const insert = `INSERT INTO kb_members (tenant_id, kb_id, subject_type, subject_id, role, created_by)
		VALUES ($1, $2, 'user', $3, $4, $5)`
	_, err := db.Exec(insert, 7, "kb-pg-sentinel", "user-1", "viewer", "owner")
	require.NoError(t, err)
	_, err = db.Exec(insert, 7, "kb-pg-sentinel", "user-1", "editor", "owner")
	require.Error(t, err, "one active membership per (kb, subject)")

	_, err = db.Exec("UPDATE kb_members SET deleted_at = CURRENT_TIMESTAMP WHERE subject_id = 'user-1'")
	require.NoError(t, err)
	_, err = db.Exec(insert, 7, "kb-pg-sentinel", "user-1", "editor", "owner")
	require.NoError(t, err)
	var total, active int
	require.NoError(t, db.QueryRow(
		"SELECT COUNT(*), SUM(CASE WHEN deleted_at IS NULL THEN 1 ELSE 0 END) FROM kb_members WHERE subject_id = 'user-1'", //nolint:lll
	).Scan(&total, &active))
	require.Equal(t, 2, total)
	require.Equal(t, 1, active)
}

// copySQLiteMigrationsExcept copies every SQLite migration file except the
// given version into a temporary repo root, so a test can start from the
// schema just before that version and exercise the real up/down files later.
func copySQLiteMigrationsExcept(t *testing.T, repoRoot string, excludedVersion int) string {
	t.Helper()
	dest := t.TempDir()
	srcDir := filepath.Join(repoRoot, "migrations", "sqlite")
	destDir := filepath.Join(dest, "migrations", "sqlite")
	require.NoError(t, os.MkdirAll(destDir, 0o755))
	entries, err := os.ReadDir(srcDir)
	require.NoError(t, err)
	copied := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			continue
		}
		version, parseErr := sqliteMigrationFileVersion(name)
		require.NoError(t, parseErr, "sqlite migration filename %s", name)
		if version == excludedVersion {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(srcDir, name))
		require.NoError(t, readErr)
		require.NoError(t, os.WriteFile(filepath.Join(destDir, name), data, 0o600))
		copied++
	}
	require.Greater(t, copied, 0)
	return dest
}

// copyKBMembersMigrationFiles adds the new SQLite up/down files to a temp root.
func copyKBMembersMigrationFiles(t *testing.T, repoRoot, destDir string) {
	t.Helper()
	srcDir := filepath.Join(repoRoot, "migrations", "sqlite")
	for _, suffix := range []string{".up.sql", ".down.sql"} {
		name := fmt.Sprintf("%06d_kb_members%s", kbMembersSQLiteVersion, suffix)
		data, err := os.ReadFile(filepath.Join(srcDir, name))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(destDir, name), data, 0o600))
	}
}

// sqliteMigrationFileVersion parses the leading version of a migration file.
func sqliteMigrationFileVersion(name string) (int, error) {
	var version int
	_, err := fmt.Sscanf(name, "%d_", &version)
	return version, err
}

// newSQLiteMigrate returns a migrate instance over an already-open SQLite
// database and a local migration directory.
func newSQLiteMigrate(t *testing.T, db *sql.DB, migrationsDir string) *migrate.Migrate {
	t.Helper()
	driver, err := sqlite3migrate.WithInstance(db, &sqlite3migrate.Config{})
	require.NoError(t, err)
	m, err := migrate.NewWithDatabaseInstance("file://"+filepath.ToSlash(migrationsDir), "sqlite3", driver)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = m.Close() })
	return m
}

func readKBMembersMigrationSQL(t *testing.T, root, dialect, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "migrations", dialect, name))
	require.NoError(t, err)
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func postgresTableExists(t *testing.T, db *sql.DB, table string) bool {
	t.Helper()
	var count int
	require.NoError(t, db.QueryRow(
		"SELECT COUNT(*) FROM information_schema.tables WHERE table_name = $1 AND table_schema = current_schema()",
		table,
	).Scan(&count))
	return count == 1
}

func postgresColumnExists(t *testing.T, db *sql.DB, table, column string) bool {
	t.Helper()
	var count int
	require.NoError(t, db.QueryRow(
		`SELECT COUNT(*) FROM information_schema.columns
		 WHERE table_name = $1 AND column_name = $2 AND table_schema = current_schema()`,
		table, column,
	).Scan(&count))
	return count == 1
}

func postgresIndexExists(t *testing.T, db *sql.DB, index string) bool {
	t.Helper()
	var count int
	require.NoError(t, db.QueryRow(
		"SELECT COUNT(*) FROM pg_indexes WHERE indexname = $1 AND schemaname = current_schema()",
		index,
	).Scan(&count))
	return count == 1
}
