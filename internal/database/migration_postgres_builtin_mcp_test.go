package database

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/mcp"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// TestPostgresBuiltinMCPLoaderSkipsUnchangedRows runs against a real
// PostgreSQL (see TestPostgresMigrationsServeAgentHistory for how to start
// one). trigger_mcp_services_updated_at sets updated_at on every UPDATE, and
// cached MCP connections are versioned by updated_at, so a restart with an
// unchanged builtin_mcp.yaml must not issue any UPDATE.
func TestPostgresBuiltinMCPLoaderSkipsUnchangedRows(t *testing.T) {
	dsn := os.Getenv("WEKNORA_MIGRATION_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_MIGRATION_TEST_POSTGRES_DSN to run PostgreSQL migration tests")
	}
	chdirAndRestore(t, sqliteRepoRoot(t))
	require.NoError(t, RunMigrationsWithOptions(dsn, MigrationOptions{}))

	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := gorm.Open(postgres.Open(dsn+sep+"TimeZone=UTC"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	const id = "builtin-pgtest"
	t.Cleanup(func() { db.Exec("DELETE FROM mcp_services WHERE id = ?", id) })
	dir := t.TempDir()
	// Allow the fixture hostname so the loader test can run without DNS.
	t.Setenv("SSRF_WHITELIST", "builtin-mcp.test")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "builtin_mcp.yaml"), []byte(`
builtin_mcp_services:
  - id: builtin-pgtest
    name: PG test builtin
    url: https://builtin-mcp.test/mcp
    auth: { type: oauth, client_id: c, client_secret: s, scopes: "a b" }
`), 0o644))
	t.Setenv("BUILTIN_MCP_CONFIG", "")

	ctx := context.Background()
	require.NoError(t, mcp.LoadBuiltinServices(ctx, db, dir))
	var first types.MCPService
	require.NoError(t, db.Where("id = ?", id).First(&first).Error)
	require.Equal(t, mcp.BuiltinServicesManagedBy, first.ManagedBy)

	require.NoError(t, mcp.LoadBuiltinServices(ctx, db, dir))
	var second types.MCPService
	require.NoError(t, db.Where("id = ?", id).First(&second).Error)
	require.True(t, first.UpdatedAt.Equal(second.UpdatedAt), "an unchanged entry must not be updated")
}
