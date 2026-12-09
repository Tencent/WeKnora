package database

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPostgresMigrationsKeepLongWikiFinalizeDedupKeys guards migration 000141.
// Wiki finalize uses a page slug as the dedup key, and those slugs can be
// longer than the original varchar(128) column. The down migration must also
// refuse to narrow the column while a long live key remains, rather than
// truncating or failing after partially dropping data.
func TestPostgresMigrationsKeepLongWikiFinalizeDedupKeys(t *testing.T) {
	dsn := os.Getenv("WEKNORA_MIGRATION_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_MIGRATION_TEST_POSTGRES_DSN to run PostgreSQL migration tests")
	}
	root := sqliteRepoRoot(t)
	chdirAndRestore(t, root)
	require.NoError(t, RunMigrationsWithOptions(dsn, MigrationOptions{}))

	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	var columnType string
	require.NoError(t, db.QueryRow(`
		SELECT data_type
		FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND table_name = 'task_pending_ops'
		  AND column_name = 'dedup_key'`).Scan(&columnType))
	require.Equal(t, "text", columnType)

	longKey := strings.Repeat("section/", 32) + "leaf"
	require.Greater(t, len(longKey), 128)
	_, err = db.Exec(`
		INSERT INTO task_pending_ops
			(tenant_id, task_type, scope, scope_id, op, dedup_key)
		VALUES
			(990141, 'wiki:finalize', 'knowledge_base', 'kb-990141', 'slug', $1)`,
		longKey)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM task_pending_ops WHERE tenant_id = 990141`)
	})

	var stored string
	require.NoError(t, db.QueryRow(`
		SELECT dedup_key
		FROM task_pending_ops
		WHERE tenant_id = 990141`).Scan(&stored))
	require.Equal(t, longKey, stored)

	down, err := os.ReadFile(filepath.Join(
		root, "migrations/versioned/000141_task_pending_dedup_text.down.sql"))
	require.NoError(t, err)
	_, err = db.Exec(string(down))
	require.ErrorContains(t, err, "Cannot narrow dedup_key while keys longer than 128 characters remain")

	require.NoError(t, db.QueryRow(`
		SELECT data_type
		FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND table_name = 'task_pending_ops'
		  AND column_name = 'dedup_key'`).Scan(&columnType))
	require.Equal(t, "text", columnType)
}
