package database

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSQLiteLegacyV07BaselineUpgradePaths(t *testing.T) {
	// v0.7.0 / v0.7.1 / v0.7.2 released Lite databases lacked tables/columns
	// added in-place to 000000_init.up.sql before v0.8.0 (such as wiki_pages and
	// messages.artifacts), and v0.7.0 already had embed_channels.allow_memory.
	// Verify fail-fast migration upgrades all of them cleanly without data loss.
	t.Run("v0.7.2 missing messages.artifacts and tenant_sandbox_configs upgrades cleanly", func(t *testing.T) {
		v072Path := filepath.Join(t.TempDir(), "clean_v072.db")
		v072Dir := stageSQLiteMigrationsUpTo(t, 2)
		require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{
			SQLiteDBPath:  v072Path,
			MigrationsDir: v072Dir,
		}))
		v072DB, err := sql.Open("sqlite3", BuildSQLiteMigrateDSN(v072Path))
		require.NoError(t, err)
		t.Cleanup(func() { _ = v072DB.Close() })
		for _, sqlStmt := range []string{
			`DROP TABLE tenant_sandbox_configs`,
			`ALTER TABLE messages DROP COLUMN artifacts`,
			`ALTER TABLE sessions DROP COLUMN sandbox_config_id`,
		} {
			_, err := v072DB.Exec(sqlStmt)
			require.NoError(t, err)
		}
		require.NoError(t, v072DB.Close())

		// Upgrade to latest embedded migrations: must succeed and match PG schema.
		require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{
			SQLiteDBPath: v072Path,
		}))
		upgraded, err := sql.Open("sqlite3", BuildSQLiteReadDSN(v072Path))
		require.NoError(t, err)
		t.Cleanup(func() { _ = upgraded.Close() })
		assertSQLiteMatchesPostgresSchema(t, upgraded)
	})

	t.Run("v0.7.0 missing wiki tables and pre-existing allow_memory upgrades without losing data", func(t *testing.T) {
		v070Path := filepath.Join(t.TempDir(), "clean_v070.db")
		v070Dir := stageSQLiteMigrationsUpTo(t, 0)
		require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{
			SQLiteDBPath:  v070Path,
			MigrationsDir: v070Dir,
		}))
		v070DB, err := sql.Open("sqlite3", BuildSQLiteMigrateDSN(v070Path))
		require.NoError(t, err)
		t.Cleanup(func() { _ = v070DB.Close() })

		// Simulate v0.7.0 schema: no wiki tables, no chunk_revisions/tenant_sandbox_configs,
		// missing in-place v0.7.2+ columns, and embed_channels.allow_memory already present.
		for _, sqlStmt := range []string{
			`DROP TABLE wiki_pages`,
			`DROP TABLE wiki_folders`,
			`DROP TABLE wiki_page_issues`,
			`DROP TABLE wiki_page_revisions`,
			`DROP TABLE chunk_revisions`,
			`DROP TABLE tenant_sandbox_configs`,
			`ALTER TABLE messages DROP COLUMN artifacts`,
			`ALTER TABLE sessions DROP COLUMN sandbox_config_id`,
			`ALTER TABLE knowledges DROP COLUMN custom_metadata`,
			`ALTER TABLE embed_channels ADD COLUMN allow_memory INTEGER NOT NULL DEFAULT 0`,
			`INSERT INTO tenants (id, name, business) VALUES (1, 'legacy-v070', 'test')`,
			`INSERT INTO embed_channels (id, tenant_id, name, allow_memory) VALUES ('ec-1', 1, 'ch', 1)`,
		} {
			_, err := v070DB.Exec(sqlStmt)
			require.NoError(t, err)
		}
		require.NoError(t, v070DB.Close())

		// Upgrade to latest embedded migrations: must succeed, keep allow_memory=1, and match PG schema.
		require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{
			SQLiteDBPath: v070Path,
		}))
		upgraded, err := sql.Open("sqlite3", BuildSQLiteReadDSN(v070Path))
		require.NoError(t, err)
		t.Cleanup(func() { _ = upgraded.Close() })

		var allowMem int
		require.NoError(t, upgraded.QueryRow(
			`SELECT allow_memory FROM embed_channels WHERE id = 'ec-1'`,
		).Scan(&allowMem))
		require.Equal(t, 1, allowMem, "existing v0.7.0 allow_memory setting must be preserved")
		assertSQLiteMatchesPostgresSchema(t, upgraded)
	})
}
