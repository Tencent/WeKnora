package database

import (
	"context"
	"database/sql"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"

	_ "github.com/lib/pq"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/migrations"
	"github.com/stretchr/testify/require"
)

// TestPrepareWorkspaceStoreIntegration runs the real bind-time sequence (probe,
// business migrations with app.skip_embedding=true, retriever migrations) on
// a disposable database. Set WEKNORA_WORKSPACE_STORE_TEST_DSN to an empty
// database on a ParadeDB instance with pg_search, vector, uuid-ossp and
// pg_trgm. The test must run on its own in the
// package (`-run TestPrepareWorkspaceStoreIntegration`): the SSRF whitelist is
// read once per process, and the probe dials through the SSRF-safe dialer.
func TestPrepareWorkspaceStoreIntegration(t *testing.T) {
	dsn := os.Getenv("WEKNORA_WORKSPACE_STORE_TEST_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_WORKSPACE_STORE_TEST_DSN to a disposable database")
	}
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	host, port, err := net.SplitHostPort(parsed.Host)
	require.NoError(t, err)
	password, _ := parsed.User.Password()
	cfg := types.ConnectionConfig{
		Addr:     net.JoinHostPort(host, port),
		Username: parsed.User.Username(),
		Password: password,
		Database: strings.TrimPrefix(parsed.Path, "/"),
		SSLMode:  parsed.Query().Get("sslmode"),
	}
	t.Setenv("SSRF_WHITELIST", host)

	ctx := context.Background()
	caps, err := PrepareWorkspaceStore(ctx, cfg, true)
	require.NoError(t, err)
	require.True(t, caps.RetrievalReady())
	require.Equal(t, "pg_search", caps.Keyword)

	rawDB, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = rawDB.Close() })

	// Both migration sets are recorded in their own version table.
	var businessVersion, retrieverVersion uint
	require.NoError(t, rawDB.QueryRow("SELECT version FROM schema_migrations").Scan(&businessVersion))
	require.NoError(t, rawDB.QueryRow("SELECT version FROM retriever_schema_migrations").Scan(&retrieverVersion))
	require.Equal(t, uint(latestEmbeddedMigrationVersion(t, migrations.VersionedFS, "versioned")), businessVersion)
	require.Equal(t, uint(1), retrieverVersion)

	// The content plane and its keyword index exist in this database.
	for _, table := range []string{"chunks", "chunk_revisions", "chunk_images", "embeddings"} {
		var present bool
		require.NoError(t, rawDB.QueryRow(
			"SELECT to_regclass($1) IS NOT NULL", "public."+table).Scan(&present), table)
		require.True(t, present, "table %s must exist in the workspace store", table)
	}
	var indexdef string
	require.NoError(t, rawDB.QueryRow(
		"SELECT indexdef FROM pg_indexes WHERE indexname = 'embeddings_search_idx'").Scan(&indexdef))
	require.Contains(t, indexdef, "USING bm25")

	// Bind and the startup upgrade both converge without error on a prepared
	// store, whichever retrieval requirement the caller passes.
	_, err = PrepareWorkspaceStore(ctx, cfg, false)
	require.NoError(t, err)
	_, err = PrepareWorkspaceStore(ctx, cfg, true)
	require.NoError(t, err)
}
