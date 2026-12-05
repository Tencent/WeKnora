package database

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSQLiteKBReadAccessUpgradePreservesExistingRows(t *testing.T) {
	root := sqliteRepoRoot(t)
	chdirAndRestore(t, copySQLiteMigrationsThrough(t, root, 55))
	path := filepath.Join(t.TempDir(), "policy.db")
	opts := MigrationOptions{SQLiteDBPath: path}
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", opts))
	db := openSQLiteDB(t, path)
	_, err := db.Exec(`INSERT INTO knowledge_bases
		(id, name, tenant_id, embedding_model_id, summary_model_id) VALUES ('existing', 'Existing', 7, '', '')`)
	require.NoError(t, err)

	chdirAndRestore(t, root)
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", opts))
	var policy sql.NullString
	var name string
	require.NoError(t,
		db.QueryRow("SELECT read_access, name FROM knowledge_bases WHERE id = 'existing'").Scan(&policy, &name))
	require.False(t, policy.Valid, "existing rows retain legacy access until configured")
	require.Equal(t, "Existing", name)
	const restricted = `{"mode":"restricted","user_ids":["selected-user"]}`
	_, err = db.Exec("UPDATE knowledge_bases SET read_access = ? WHERE id = 'existing'", restricted)
	require.NoError(t, err)
	require.NoError(t, db.QueryRow("SELECT read_access FROM knowledge_bases WHERE id = 'existing'").Scan(&policy))
	require.Equal(t, restricted, policy.String)
}
