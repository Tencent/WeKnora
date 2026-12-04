package repository

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func oauthTimestampMigration(t *testing.T, direction string) string {
	t.Helper()
	root, err := os.Getwd()
	require.NoError(t, err)
	for range 6 {
		path := filepath.Join(root, "migrations", "versioned", "003061_mcp_oauth_timestamp_tz."+direction+".sql")
		if data, err := os.ReadFile(path); err == nil {
			return string(data)
		}
		root = filepath.Dir(root)
	}
	t.Fatal("frozen OAuth timestamp migration source required")
	return ""
}

func TestMCPOAuthTimestampPostgresMigration(t *testing.T) {
	// This fixture intentionally changes SELECT result types on one connection.
	// Reuse syncdb's describe_exec mode; never retry a production operation to
	// recover an invalid cached plan after DDL.
	t.Setenv("SYNC_EXECUTION_POSTGRES_PUBLIC_EXTENSIONS", "1")
	for _, zone := range []string{"UTC", "Asia/Shanghai", "America/New_York"} {
		t.Run(zone, func(t *testing.T) {
			db := syncdb.Open(t, "postgres")
			var database string
			require.NoError(t, db.Raw("SELECT current_database()").Scan(&database).Error)
			// The deletion and full-backend gates include migration tests in
			// their existing disposable database; keep the UUID schema fence.
			require.Contains(t, []string{"weknora_evaluation_dataset_test", "feishu_atomic_test"}, database)
			pool, err := db.DB()
			require.NoError(t, err)
			pool.SetMaxOpenConns(1)
			pool.SetMaxIdleConns(1)
			require.NoError(t, db.AutoMigrate(&types.MCPOAuthToken{}, &types.MCPOAuthClient{}))
			// The names are fixed fixture cases, never caller-supplied SQL.
			require.NoError(t, db.Exec("SET TIME ZONE '"+zone+"'").Error)
			columns := [][2]string{
				{"mcp_oauth_tokens", "expires_at"},
				{"mcp_oauth_tokens", "created_at"},
				{"mcp_oauth_tokens", "updated_at"},
				{"mcp_oauth_clients", "created_at"},
				{"mcp_oauth_clients", "updated_at"},
			}
			for _, field := range columns {
				require.NoError(t, db.Exec(fmt.Sprintf(
					"ALTER TABLE %s ALTER COLUMN %s TYPE TIMESTAMP WITHOUT TIME ZONE USING %s AT TIME ZONE 'UTC'",
					field[0], field[1], field[1],
				)).Error)
			}
			repo := NewMCPOAuthRepository(db)
			ctx := context.Background()
			principal := types.Principal{Type: types.PrincipalAPIExternalUser, ID: "7:utc-fixture"}
			expiresAt := time.Date(2026, 10, 12, 21, 3, 32, 123456000, time.FixedZone("UTC+9", 9*60*60))
			require.NoError(t, repo.SaveTokenForPrincipal(ctx, &types.MCPOAuthToken{
				TenantID: 7, PrincipalType: principal.Type, PrincipalID: principal.ID, ServiceID: "service",
				AccessToken: "synthetic-token", TokenType: "Bearer", ExpiresAt: expiresAt,
			}))
			loaded, err := repo.GetTokenForPrincipal(ctx, 7, principal, "service")
			require.NoError(t, err)
			require.True(t, loaded.ExpiresAt.Equal(expiresAt), "UTC writer must work before promotion")
			// Existing literals retain their historic UTC-reader interpretation;
			// no inference is made about the original writer's local zone.
			require.NoError(t, db.Exec(`INSERT INTO mcp_oauth_tokens
 (id,tenant_id,user_id,principal_type,principal_id,service_id,access_token,expires_at,
 created_at,updated_at,refresh_lease_id,refresh_lease_until)
 VALUES ('legacy',7,'legacy','web_user','legacy','service','synthetic-legacy',
 TIMESTAMP '2026-10-12 12:03:32.123456',TIMESTAMP '2026-10-12 12:03:32.123456',TIMESTAMP '2026-10-12 12:03:32.123456',
 'lease',TIMESTAMPTZ '2026-10-12 21:03:32.123456+09')`).Error)
			require.NoError(t, db.Exec(`INSERT INTO mcp_oauth_clients
 (id,tenant_id,service_id,client_id,client_secret,created_at,updated_at)
 VALUES ('legacy-client',7,'service','synthetic-client','opaque-fixture',
 TIMESTAMP '2026-10-12 12:03:32.123456',TIMESTAMP '2026-10-12 12:03:32.123456')`).Error)
			fingerprints := func() []string {
				var values []string
				require.NoError(t, db.Raw(`SELECT md5(row_to_json(t)::text) FROM (
 SELECT id,tenant_id,user_id,principal_type,principal_id,service_id,access_token,refresh_token,
 token_type,refresh_lease_id,refresh_lease_until FROM mcp_oauth_tokens ORDER BY id) t`).Scan(&values).Error)
				var clients []string
				require.NoError(t, db.Raw(`SELECT md5(row_to_json(t)::text) FROM (
 SELECT id,tenant_id,service_id,client_id,client_secret,redirect_uri FROM mcp_oauth_clients ORDER BY id) t`).
					Scan(&clients).Error)
				values = append(values, clients...)
				return values
			}
			before := fingerprints()
			assertLegacy := func() {
				var expiry, lease time.Time
				query := "SELECT expires_at,refresh_lease_until FROM mcp_oauth_tokens WHERE id='legacy'"
				require.NoError(t, db.Raw(query).Row().Scan(&expiry, &lease))
				require.True(t, expiry.Equal(expiresAt))
				require.True(t, lease.Equal(expiresAt), "refresh lease instant must remain untouched")
				for _, field := range columns {
					var instant time.Time
					id := "legacy"
					if field[0] == "mcp_oauth_clients" {
						id = "legacy-client"
					}
					require.NoError(t, db.Raw(fmt.Sprintf("SELECT %s FROM %s WHERE id=?", field[1], field[0]), id).
						Row().Scan(&instant))
					require.True(t, instant.Equal(expiresAt),
						"preserve every legacy timestamp at microsecond precision")
				}
				require.Equal(t, before, fingerprints(), "principal, token material and lease must remain exact")
			}
			assertTypes := func(expected string) {
				for _, field := range columns {
					var actual string
					require.NoError(t, db.Raw(`SELECT data_type FROM information_schema.columns
 WHERE table_schema=current_schema() AND table_name=? AND column_name=?`, field[0], field[1]).
						Scan(&actual).Error)
					require.Equal(t, expected, actual)
				}
			}
			up := oauthTimestampMigration(t, "up")
			require.NoError(t, db.Exec(up).Error)
			assertTypes("timestamp with time zone")
			assertLegacy()
			// Repeating an already-committed type promotion must never apply the
			// current session offset again. Runtime dirty auto-recovery stays off.
			require.NoError(t, db.Exec(up).Error)
			assertLegacy()
			// Direct writers also preserve non-UTC instants once the column is typed.
			require.NoError(t, db.Exec("UPDATE mcp_oauth_tokens SET expires_at=? WHERE principal_id=?",
				expiresAt, principal.ID).Error)
			loaded, err = repo.GetTokenForPrincipal(ctx, 7, principal, "service")
			require.NoError(t, err)
			require.True(t, loaded.ExpiresAt.Equal(expiresAt))
			down := oauthTimestampMigration(t, "down")
			require.NoError(t, db.Exec(down).Error)
			assertTypes("timestamp without time zone")
			assertLegacy()
			require.NoError(t, db.Exec(down).Error)
			assertLegacy()
			require.NoError(t, db.Exec(up).Error)
			assertLegacy()
			// Refuse an unexpected schema, rolling back earlier column changes
			// from the same DO transaction rather than publishing a partial type fix.
			require.NoError(t, db.Exec(down).Error)
			require.NoError(t, db.Exec(`ALTER TABLE mcp_oauth_clients
 ALTER COLUMN updated_at TYPE TEXT USING updated_at::text`).Error)
			require.Error(t, db.Exec(up).Error)
			var unchanged string
			require.NoError(t, db.Raw(`SELECT data_type FROM information_schema.columns
 WHERE table_schema=current_schema() AND table_name='mcp_oauth_tokens' AND column_name='expires_at'`).
				Scan(&unchanged).Error)
			require.Equal(t, "timestamp without time zone", unchanged)
			var invalid string
			require.NoError(t, db.Raw(`SELECT data_type FROM information_schema.columns
 WHERE table_schema=current_schema() AND table_name='mcp_oauth_clients' AND column_name='updated_at'`).
				Scan(&invalid).Error)
			require.Equal(t, "text", invalid, "failed promotion must not reinterpret the unsupported column")
			require.Equal(t, before, fingerprints())
		})
	}
}
