package database

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSQLiteManualRevisionsUpgradeKeepsSourceAndStoresHistory(t *testing.T) {
	root := sqliteRepoRoot(t)
	chdirAndRestore(t, copySQLiteMigrationsThrough(t, root, 55))
	path := filepath.Join(t.TempDir(), "history.db")
	opts := MigrationOptions{SQLiteDBPath: path}
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", opts))
	db := openSQLiteDB(t, path)
	_, err := db.Exec(`INSERT INTO knowledge_bases
        (id, name, tenant_id, embedding_model_id, summary_model_id) VALUES ('kb', 'Existing', 7, '', '')`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO knowledges
        (id, tenant_id, knowledge_base_id, type, title, source, metadata)
        VALUES ('doc', 7, 'kb', 'manual', 'Existing', 'manual', '{"content":"Old source","version":1}')`)
	require.NoError(t, err)
	chdirAndRestore(t, root)
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", opts))
	var metadata string
	require.NoError(t, db.QueryRow("SELECT metadata FROM knowledges WHERE id = 'doc'").Scan(&metadata))
	require.JSONEq(t, `{"content":"Old source","version":1}`, metadata)
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM manual_knowledge_revisions").Scan(&count))
	require.Zero(t, count, "migration must not invent historical snapshots")
	_, err = db.Exec(`INSERT INTO manual_knowledge_revisions
        (knowledge_id, tenant_id, version, title, content, status)
        VALUES ('doc', 7, 1, 'Existing', 'Old source', 'draft')`)
	require.NoError(t, err)
	var content string
	require.NoError(t, db.QueryRow(`SELECT content FROM manual_knowledge_revisions
        WHERE knowledge_id = 'doc' AND tenant_id = 7 AND version = 1`).Scan(&content))
	require.Equal(t, "Old source", content)
}
