package database

import (
	"database/sql"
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
	wikiUnusedIndexesSQLiteBaseVersion = 56
	wikiUnusedIndexesSQLiteVersion     = 57
	wikiUnusedIndexesPostgresVersion   = 143
)

func TestSQLiteDropUnusedWikiIndexesMigrationRoundTrip(t *testing.T) {
	root := sqliteRepoRoot(t)
	legacyRoot := copySQLiteMigrationsThrough(t, root, wikiUnusedIndexesSQLiteBaseVersion)
	dbPath := filepath.Join(t.TempDir(), "wiki-indexes.db")
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{
		SQLiteDBPath:  dbPath,
		MigrationsDir: filepath.Join(legacyRoot, "migrations", "sqlite"),
	}))

	chdirAndRestore(t, root)
	db, err := sql.Open("sqlite3", dbPath+"?_foreign_keys=on&_busy_timeout=5000")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	dropped := []string{"idx_wiki_pages_parent_slug", "idx_wiki_pages_tree"}
	retained := []string{
		"idx_wiki_pages_kb_slug",
		"idx_wiki_pages_kb_id",
		"idx_wiki_pages_page_type",
		"idx_wiki_pages_folder",
	}

	for _, idx := range dropped {
		require.True(t, sqliteIndexExists(t, db, idx), "expected %s before migration 000057", idx)
	}
	for _, idx := range retained {
		require.True(t, sqliteIndexExists(t, db, idx), "expected %s before migration 000057", idx)
	}
	require.False(t, sqliteIndexExists(t, db, "idx_wiki_pages_folder_id"),
		"SQLite baseline never created idx_wiki_pages_folder_id")

	driver, err := sqlite3migrate.WithInstance(db, &sqlite3migrate.Config{})
	require.NoError(t, err)
	m, err := migrate.NewWithDatabaseInstance("file://migrations/sqlite", "sqlite3", driver)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = m.Close() })

	require.NoError(t, m.Migrate(wikiUnusedIndexesSQLiteVersion))
	for _, idx := range dropped {
		require.False(t, sqliteIndexExists(t, db, idx), "migration 000057 must drop %s", idx)
	}
	for _, idx := range retained {
		require.True(t, sqliteIndexExists(t, db, idx), "migration 000057 must retain %s", idx)
	}

	// Rollback must restore only the indexes SQLite actually had before 000057.
	require.NoError(t, m.Migrate(wikiUnusedIndexesSQLiteBaseVersion))
	for _, idx := range dropped {
		require.True(t, sqliteIndexExists(t, db, idx), "rollback 000057 must restore %s", idx)
	}
	require.False(t, sqliteIndexExists(t, db, "idx_wiki_pages_folder_id"),
		"rollback 000057 must not create PostgreSQL-only idx_wiki_pages_folder_id")

	require.NoError(t, m.Migrate(wikiUnusedIndexesSQLiteVersion))
	for _, idx := range dropped {
		require.False(t, sqliteIndexExists(t, db, idx), "re-applying 000057 must drop %s", idx)
	}
}

func TestPostgresDropUnusedWikiIndexesMigrationRoundTrip(t *testing.T) {
	dsn := os.Getenv("WEKNORA_MIGRATION_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_MIGRATION_TEST_POSTGRES_DSN to run PostgreSQL migration tests")
	}
	root := sqliteRepoRoot(t)
	chdirAndRestore(t, root)
	require.NoError(t, RunMigrationsWithOptions(dsn, MigrationOptions{}))
	t.Cleanup(func() {
		require.NoError(t, RunMigrationsWithOptions(dsn, MigrationOptions{}))
	})

	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	dropped := []string{
		"idx_wiki_pages_fulltext",
		"idx_wiki_pages_source_refs_text",
		"idx_wiki_pages_tree",
		"idx_wiki_pages_parent_slug",
		"idx_wiki_pages_folder_id",
	}
	retained := []string{
		"idx_wiki_pages_kb_slug",
		"idx_wiki_pages_kb_id",
		"idx_wiki_pages_page_type",
		"idx_wiki_pages_folder",
		"idx_wiki_pages_title_trgm",
		"idx_wiki_pages_source_refs",
	}

	assertIndexExists := func(name string, want bool, phase string) {
		t.Helper()
		var count int
		require.NoError(t, db.QueryRow(
			`SELECT COUNT(*) FROM pg_indexes
			 WHERE schemaname = current_schema() AND tablename = 'wiki_pages' AND indexname = $1`,
			name,
		).Scan(&count))
		if want {
			require.Equal(t, 1, count, "%s: expected index %s to exist", phase, name)
		} else {
			require.Zero(t, count, "%s: expected index %s to be absent", phase, name)
		}
	}

	for _, idx := range dropped {
		assertIndexExists(idx, false, "after up")
	}
	for _, idx := range retained {
		assertIndexExists(idx, true, "after up")
	}

	m, err := migrate.New("file://migrations/versioned", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = m.Close() })

	require.NoError(t, ignoreNoChange(m.Migrate(versionedMigrationBefore(t, root, wikiUnusedIndexesPostgresVersion))))
	for _, idx := range dropped {
		assertIndexExists(idx, true, "after down")
	}
	for _, idx := range retained {
		assertIndexExists(idx, true, "after down")
	}

	require.NoError(t, RunMigrationsWithOptions(dsn, MigrationOptions{}))
	for _, idx := range dropped {
		assertIndexExists(idx, false, "after re-up")
	}
	for _, idx := range retained {
		assertIndexExists(idx, true, "after re-up")
	}
}

// TestPostgresDropUnusedWikiIndexesLegacyUpgradeEnsuresCompositeFolderIndex
// simulates a database upgraded from v0.6.2 whose 000037 predated
// idx_wiki_pages_folder and whose 000061 only created idx_wiki_pages_folder_id.
// Applying 000143 must create idx_wiki_pages_folder before dropping the
// single-column index so folder lookups remain indexed.
func TestPostgresDropUnusedWikiIndexesLegacyUpgradeEnsuresCompositeFolderIndex(t *testing.T) {
	dsn := os.Getenv("WEKNORA_MIGRATION_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_MIGRATION_TEST_POSTGRES_DSN to run PostgreSQL migration tests")
	}
	root := sqliteRepoRoot(t)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	schema := "wiki_legacy_folder_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = db.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, dropErr := db.Exec("DROP SCHEMA " + schema + " CASCADE")
		require.NoError(t, dropErr)
		require.NoError(t, db.Close())
	})
	_, err = db.Exec("SET search_path TO " + schema)
	require.NoError(t, err)
	_, err = db.Exec(`
		CREATE TABLE wiki_pages (
			id VARCHAR(36) PRIMARY KEY,
			knowledge_base_id VARCHAR(36) NOT NULL,
			page_type VARCHAR(32) NOT NULL DEFAULT 'summary',
			title VARCHAR(512) NOT NULL DEFAULT '',
			content TEXT NOT NULL DEFAULT '',
			parent_slug VARCHAR(255) NOT NULL DEFAULT '',
			folder_id VARCHAR(36) NOT NULL DEFAULT '',
			wiki_path VARCHAR(1024) NOT NULL DEFAULT '',
			sort_order INT NOT NULL DEFAULT 0,
			source_refs JSONB DEFAULT '[]'::JSONB
		);
		CREATE INDEX idx_wiki_pages_folder_id ON wiki_pages (folder_id);
	`)
	require.NoError(t, err)

	upSQL, err := os.ReadFile(filepath.Join(
		root, "migrations", "versioned", "000143_drop_unused_wiki_indexes.up.sql",
	))
	require.NoError(t, err)
	_, err = db.Exec(string(upSQL))
	require.NoError(t, err)

	assertSchemaIndex := func(name string, want bool) {
		t.Helper()
		var count int
		require.NoError(t, db.QueryRow(
			`SELECT COUNT(*) FROM pg_indexes
			 WHERE schemaname = $1 AND tablename = 'wiki_pages' AND indexname = $2`,
			schema, name,
		).Scan(&count))
		if want {
			require.Equal(t, 1, count, "expected %s in %s", name, schema)
		} else {
			require.Zero(t, count, "expected %s absent in %s", name, schema)
		}
	}
	assertSchemaIndex("idx_wiki_pages_folder", true)
	assertSchemaIndex("idx_wiki_pages_folder_id", false)

	downSQL, err := os.ReadFile(filepath.Join(
		root, "migrations", "versioned", "000143_drop_unused_wiki_indexes.down.sql",
	))
	require.NoError(t, err)
	_, err = db.Exec(string(downSQL))
	require.NoError(t, err)
	assertSchemaIndex("idx_wiki_pages_folder", true)
	assertSchemaIndex("idx_wiki_pages_folder_id", true)
}
