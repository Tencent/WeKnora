package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

func qualityFixture(t *testing.T) *pgx.Conn {
	t.Helper()
	dsn := os.Getenv("WIKI_FOLDER_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("requires disposable loopback PostgreSQL")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", u.Hostname())
	require.Contains(t, []string{"/physical_call_test", "/wiki_regression"}, u.Path)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	schema := fmt.Sprintf("folder_quality_%x", [8]byte(randBytes(t)))
	_, err = conn.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize())
	require.NoError(t, err)
	t.Cleanup(func() {
		_, e := conn.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		require.NoError(t, e)
		require.NoError(t, conn.Close(ctx))
	})
	_, err = conn.Exec(ctx, "SET search_path TO "+pgx.Identifier{schema}.Sanitize())
	require.NoError(t, err)
	_, err = conn.Exec(ctx, `
CREATE TABLE tenants(id bigint PRIMARY KEY,status text,deleted_at timestamptz);
CREATE TABLE knowledge_bases(id text PRIMARY KEY,tenant_id bigint,deleted_at timestamptz);
CREATE TABLE wiki_folders(id text PRIMARY KEY,knowledge_base_id text,tenant_id bigint,
 parent_id text DEFAULT '',origin text DEFAULT 'unknown',retain_empty boolean DEFAULT true,
 name text DEFAULT '',deleted_at timestamptz);
CREATE TABLE wiki_pages(id text PRIMARY KEY,folder_id text,status text,deleted_at timestamptz);
CREATE TABLE task_pending_ops(scope_id text,payload jsonb,scope text DEFAULT 'knowledge_base',
 task_type text DEFAULT 'wiki:ingest',op text DEFAULT 'ingest',claimed_at timestamptz);
CREATE TABLE wiki_generation_checkpoints(knowledge_base_id text,state text);
INSERT INTO tenants VALUES(1,'active',NULL);
INSERT INTO knowledge_bases VALUES('kb',1,NULL);
INSERT INTO wiki_folders(id,knowledge_base_id,tenant_id,origin,retain_empty)
 VALUES('automatic','kb',1,'ai',false);`)
	require.NoError(t, err)
	return conn
}

func randBytes(t *testing.T) []byte {
	t.Helper()
	b := make([]byte, 8)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return b
}

func TestWikiFolderQualityBackupAndIdempotentRestore(t *testing.T) {
	conn := qualityFixture(t)
	ctx := t.Context()
	plan, err := audit(ctx, conn)
	require.NoError(t, err)
	require.Len(t, plan.Folders, 1)
	// A backup failure must precede every database mutation.
	_, err = apply(ctx, conn, plan, filepath.Join(t.TempDir(), "missing", "backup.json"), false)
	require.Error(t, err)
	var live bool
	require.NoError(
		t,
		conn.QueryRow(ctx, "SELECT deleted_at IS NULL FROM wiki_folders WHERE id='automatic'").Scan(&live),
	)
	require.True(t, live)
	backup := filepath.Join(t.TempDir(), "backup.json")
	count, err := apply(ctx, conn, plan, backup, false)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	count, err = apply(ctx, conn, plan, filepath.Join(t.TempDir(), "retry.json"), false)
	require.NoError(t, err)
	require.Zero(t, count)
	saved, err := readPlan(backup)
	require.NoError(t, err)
	require.Len(t, saved.Folders, 1)
	count, err = apply(ctx, conn, saved, filepath.Join(t.TempDir(), "before-restore.json"), true)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	count, err = apply(ctx, conn, saved, filepath.Join(t.TempDir(), "restore-retry.json"), true)
	require.NoError(t, err)
	require.Zero(t, count)
	require.NoError(
		t,
		conn.QueryRow(ctx, "SELECT deleted_at IS NULL FROM wiki_folders WHERE id='automatic'").Scan(&live),
	)
	require.True(t, live)
}

func TestWikiFolderQualityRejectsRetentionWorkAndContent(t *testing.T) {
	for _, mutation := range []string{
		"UPDATE wiki_folders SET origin='manual'",
		"UPDATE wiki_folders SET origin='unknown'",
		"UPDATE wiki_folders SET retain_empty=true",
		"UPDATE wiki_folders SET name='human rename'",
		"INSERT INTO wiki_pages VALUES('page','automatic','published',NULL)",
		"INSERT INTO wiki_pages VALUES('page','automatic','archived',NULL)",
		"INSERT INTO wiki_folders(id,knowledge_base_id,tenant_id,parent_id) " +
			"VALUES('child','kb',1,'automatic')",
		"INSERT INTO task_pending_ops(scope_id,payload) VALUES('kb','{}')",
		`INSERT INTO task_pending_ops(scope_id,payload) VALUES('elsewhere','{"folder_id":"automatic"}')`,
		"INSERT INTO wiki_generation_checkpoints VALUES('kb','generating')",
		"UPDATE tenants SET status='disabled'",
	} {
		t.Run(mutation, func(t *testing.T) {
			conn := qualityFixture(t)
			ctx := t.Context()
			plan, err := audit(ctx, conn)
			require.NoError(t, err)
			require.Len(t, plan.Folders, 1)
			_, err = conn.Exec(ctx, mutation)
			require.NoError(t, err)
			count, err := apply(ctx, conn, plan, filepath.Join(t.TempDir(), "backup.json"), false)
			require.NoError(t, err)
			require.Zero(t, count)
			var live bool
			require.NoError(
				t,
				conn.QueryRow(ctx, "SELECT deleted_at IS NULL FROM wiki_folders WHERE id='automatic'").Scan(&live),
			)
			require.True(t, live)
		})
	}
}

func TestWikiFolderQualityTerminalReceiptsDoNotBlockCleanup(t *testing.T) {
	conn := qualityFixture(t)
	ctx := t.Context()
	_, err := conn.Exec(ctx, `INSERT INTO task_pending_ops(scope_id,payload,scope,task_type,op) VALUES
 ('kb','{}','wiki_processing_state','wiki:state','resolved'),
 ('kb','{}','wiki_document_skip','wiki:document_skip','no_wiki'),
 ('kb','{}','wiki_document_skip','wiki:document_skip','skipped'),
 ('kb','{}','wiki_document_skip','wiki:document_skip','resolved'),
 ('kb','{}','wiki_regeneration_archive','wiki:ingest','retract'),
 ('kb','{}','wiki_page_recovery_audit','wiki:page_recovery','applied'),
 ('kb','{}','wiki_source_map_checkpoint','wiki:map_checkpoint','cached'),
 ('kb','{}','wiki_source_recovery_audit','wiki:source_recovery','observed'),
 ('kb','{}','wiki_source_recovery_plan','wiki:source_recovery','ingest_applied')`)
	require.NoError(t, err)
	plan, err := audit(ctx, conn)
	require.NoError(t, err)
	require.Len(t, plan.Folders, 1)
	count, err := apply(ctx, conn, plan, filepath.Join(t.TempDir(), "before.json"), false)
	require.NoError(t, err)
	require.Equal(t, 1, count)
}

func TestWikiFolderQualityRetainsUnknownClaimedAndReferencedReceipts(t *testing.T) {
	for _, row := range []string{
		"('kb','{}','wiki_processing_state','wiki:state','resolved',CURRENT_TIMESTAMP)",
		"('kb','{}','future_scope','wiki:future','resolved',NULL)",
		"('kb','{}',NULL,'wiki:state','resolved',NULL)",
		`('kb','{"folder_id":"automatic"}','wiki_page_recovery_audit','wiki:page_recovery','applied',NULL)`,
	} {
		t.Run(row, func(t *testing.T) {
			conn := qualityFixture(t)
			_, err := conn.Exec(t.Context(),
				"INSERT INTO task_pending_ops(scope_id,payload,scope,task_type,op,claimed_at) VALUES "+row)
			require.NoError(t, err)
			plan, err := audit(t.Context(), conn)
			require.NoError(t, err)
			require.Empty(t, plan.Folders)
		})
	}
}

func TestWikiFolderQualityRestoreRefusesChangedTombstone(t *testing.T) {
	conn := qualityFixture(t)
	ctx := t.Context()
	plan, err := audit(ctx, conn)
	require.NoError(t, err)
	backup := filepath.Join(t.TempDir(), "before.json")
	count, err := apply(ctx, conn, plan, backup, false)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	saved, err := readPlan(backup)
	require.NoError(t, err)
	_, err = conn.Exec(ctx, "UPDATE wiki_folders SET name='newer human metadata' WHERE id='automatic'")
	require.NoError(t, err)
	count, err = apply(ctx, conn, saved, filepath.Join(t.TempDir(), "restore.json"), true)
	require.NoError(t, err)
	require.Zero(t, count)
	var deleted bool
	require.NoError(
		t,
		conn.QueryRow(ctx, "SELECT deleted_at IS NOT NULL FROM wiki_folders WHERE id='automatic'").Scan(&deleted),
	)
	require.True(t, deleted)
}

func TestWikiFolderQualityPersistedCheckpointIsNotActiveWork(t *testing.T) {
	conn := qualityFixture(t)
	ctx := t.Context()
	_, err := conn.Exec(ctx, "INSERT INTO wiki_generation_checkpoints VALUES('kb','persisted')")
	require.NoError(t, err)
	plan, err := audit(ctx, conn)
	require.NoError(t, err)
	require.Len(t, plan.Folders, 1)
	count, err := apply(ctx, conn, plan, filepath.Join(t.TempDir(), "before.json"), false)
	require.NoError(t, err)
	require.Equal(t, 1, count)
}
