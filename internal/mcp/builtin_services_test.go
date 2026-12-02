package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// setupBuiltinServicesDB migrates mcp_services and mcp_oauth_clients in an
// in-memory SQLite database and adds a trigger that bumps updated_at on every
// UPDATE, like PostgreSQL's trigger_mcp_services_updated_at, so "no UPDATE
// for unchanged rows" is observable. The outbound URL check is replaced with
// one that blocks only blocked.example.test, so tests need no DNS.
func setupBuiltinServicesDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&types.MCPService{}, &types.MCPOAuthClient{}))
	require.NoError(t, db.Exec(`
CREATE TRIGGER trigger_mcp_services_updated_at AFTER UPDATE ON mcp_services
FOR EACH ROW BEGIN
  UPDATE mcp_services SET updated_at = '2099-01-01 00:00:00' WHERE id = NEW.id AND updated_at <> '2099-01-01 00:00:00';
END;`).Error)

	previous := builtinServiceURLValidator
	builtinServiceURLValidator = func(s *types.MCPService) error {
		if s.URL != nil && *s.URL == "https://blocked.example.test/mcp" {
			return errors.New("blocked by SSRF policy")
		}
		return nil
	}
	t.Cleanup(func() { builtinServiceURLValidator = previous })
	return db
}

func writeBuiltinServicesYAML(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "builtin_mcp.yaml"), []byte(body), 0o644))
	return dir
}

func loadBuiltinServiceRow(t *testing.T, db *gorm.DB, id string) *types.MCPService {
	t.Helper()
	var s types.MCPService
	if err := db.Unscoped().Where("id = ?", id).First(&s).Error; err != nil {
		require.ErrorIs(t, err, gorm.ErrRecordNotFound)
		return nil
	}
	return &s
}

const teamChatEntry = `
  - id: team-chat
    name: Team Chat
    description: Search and read team chat as yourself
    transport: http-streamable
    url: ${T_CHAT_URL}
    auth:
      type: oauth
      client_id: ${T_CHAT_CLIENT_ID}
      client_secret: ${T_CHAT_CLIENT_SECRET}
      auth_server_metadata_url: ${T_CHAT_METADATA_URL}
      scopes: ${T_CHAT_SCOPES}
    advanced: { timeout: 30, retry_count: 3, retry_delay: 1 }
`

const builtinServicesTestYAML = `
builtin_mcp_services:` + teamChatEntry + `
  - id: docs-search
    name: Docs Search
    transport: http-streamable
    url: ${T_DOCS_URL}
    auth:
      type: oauth
      scopes: ${T_DOCS_SCOPES}
`

func setBuiltinServicesTestEnv(t *testing.T) {
	t.Setenv("BUILTIN_MCP_CONFIG", "")
	t.Setenv("T_CHAT_URL", "https://chat-mcp.example.test/mcp")
	t.Setenv("T_CHAT_CLIENT_ID", "chat-client")
	t.Setenv("T_CHAT_CLIENT_SECRET", "chat-secret")
	t.Setenv("T_CHAT_METADATA_URL", "")
	t.Setenv("T_CHAT_SCOPES", "search:read history:read,users:read")
	t.Setenv("T_DOCS_URL", "https://docs.example.test/mcp")
	t.Setenv("T_DOCS_SCOPES", "")
}

func TestLoadBuiltinServicesUpsertsAndSkipsUnchangedRows(t *testing.T) {
	setBuiltinServicesTestEnv(t)
	db := setupBuiltinServicesDB(t)
	dir := writeBuiltinServicesYAML(t, builtinServicesTestYAML)
	ctx := context.Background()

	require.NoError(t, LoadBuiltinServices(ctx, db, dir))
	chat := loadBuiltinServiceRow(t, db, "team-chat")
	require.NotNil(t, chat)
	require.Equal(t, BuiltinServicesTenantID, chat.TenantID)
	require.True(t, chat.IsBuiltin)
	require.True(t, chat.Enabled)
	require.Equal(t, BuiltinServicesManagedBy, chat.ManagedBy)
	require.Equal(t, "https://chat-mcp.example.test/mcp", *chat.URL)
	require.Equal(t, types.MCPAuthOAuth, chat.AuthConfig.AuthType)
	require.Equal(t, "chat-client", chat.AuthConfig.ClientID)
	require.Equal(t, "chat-secret", chat.AuthConfig.ClientSecret)
	require.Empty(t, chat.AuthConfig.AuthServerMetadataURL)
	require.Equal(t, []string{"search:read", "history:read", "users:read"}, chat.AuthConfig.Scopes)

	docs := loadBuiltinServiceRow(t, db, "docs-search")
	require.NotNil(t, docs, "an entry without client fields (dynamic registration) loads")
	require.Empty(t, docs.AuthConfig.ClientID)
	require.Empty(t, docs.AuthConfig.ClientSecret)
	require.Empty(t, docs.AuthConfig.Scopes)
	require.Equal(t, types.GetDefaultAdvancedConfig(), docs.AdvancedConfig)

	// Second start: nothing changed, so no UPDATE is issued and the trigger
	// never fires.
	require.NoError(t, LoadBuiltinServices(ctx, db, dir))
	for _, id := range []string{"team-chat", "docs-search"} {
		row := loadBuiltinServiceRow(t, db, id)
		require.NotEqual(t, 2099, row.UpdatedAt.Year(), "unchanged row %s must not be updated", id)
	}

	// A real change is written (and the trigger fires).
	t.Setenv("T_CHAT_SCOPES", "search:read")
	require.NoError(t, LoadBuiltinServices(ctx, db, dir))
	chat = loadBuiltinServiceRow(t, db, "team-chat")
	require.Equal(t, []string{"search:read"}, chat.AuthConfig.Scopes)
	require.Equal(t, 2099, chat.UpdatedAt.Year())
	require.NotEqual(t, 2099, loadBuiltinServiceRow(t, db, "docs-search").UpdatedAt.Year())
}

func TestLoadBuiltinServicesMapsEveryAuthType(t *testing.T) {
	setBuiltinServicesTestEnv(t)
	t.Setenv("T_KEY", "key-value")
	t.Setenv("T_TOKEN", "token-value")
	t.Setenv("T_TENANT_HEADER", "acme")
	db := setupBuiltinServicesDB(t)
	dir := writeBuiltinServicesYAML(t, `
builtin_mcp_services:
  - id: no-auth
    name: No auth
    transport: sse
    url: https://none.example.test/sse
    headers: { X-Tenant: "${T_TENANT_HEADER}" }
  - id: explicit-none
    name: Explicit none
    url: https://none2.example.test/mcp
    auth: { type: none }
  - id: header-key
    name: Header key
    url: https://key.example.test/mcp
    auth: { type: api_key, api_key: "${T_KEY}", api_key_header: X-Custom-Key }
  - id: static-bearer
    name: Static bearer
    url: https://bearer.example.test/mcp
    auth: { type: bearer, token: "${T_TOKEN}" }
    advanced: { timeout: 60, retry_count: 0 }
`)
	require.NoError(t, LoadBuiltinServices(context.Background(), db, dir))

	none := loadBuiltinServiceRow(t, db, "no-auth")
	require.NotNil(t, none)
	require.Equal(t, types.MCPTransportSSE, none.TransportType)
	require.Nil(t, none.AuthConfig)
	require.Equal(t, types.MCPHeaders{"X-Tenant": "acme"}, none.Headers)
	require.Nil(t, loadBuiltinServiceRow(t, db, "explicit-none").AuthConfig)

	key := loadBuiltinServiceRow(t, db, "header-key")
	require.Equal(t, types.MCPAuthAPIKey, key.AuthConfig.AuthType)
	require.Equal(t, "key-value", key.AuthConfig.APIKey)
	require.Equal(t, "X-Custom-Key", key.AuthConfig.APIKeyHeader)

	bearer := loadBuiltinServiceRow(t, db, "static-bearer")
	require.Equal(t, types.MCPAuthBearer, bearer.AuthConfig.AuthType)
	require.Equal(t, "token-value", bearer.AuthConfig.Token)
	require.Equal(t, &types.MCPAdvancedConfig{Timeout: 60, RetryCount: 0, RetryDelay: 1}, bearer.AdvancedConfig)

	// Rerun: headers and static auth compare equal, so nothing is updated.
	require.NoError(t, LoadBuiltinServices(context.Background(), db, dir))
	for _, id := range []string{"no-auth", "explicit-none", "header-key", "static-bearer"} {
		require.NotEqual(t, 2099, loadBuiltinServiceRow(t, db, id).UpdatedAt.Year(), id)
	}
}

func TestLoadBuiltinServicesStoresSecretsEncrypted(t *testing.T) {
	setBuiltinServicesTestEnv(t)
	t.Setenv("SYSTEM_AES_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("T_TOKEN", "bearer-secret")
	db := setupBuiltinServicesDB(t)
	dir := writeBuiltinServicesYAML(t, builtinServicesTestYAML+`
  - id: static-bearer
    name: Static bearer
    url: https://bearer.example.test/mcp
    auth: { type: bearer, token: "${T_TOKEN}" }
`)
	require.NoError(t, LoadBuiltinServices(context.Background(), db, dir))

	for id, secret := range map[string]string{"team-chat": "chat-secret", "static-bearer": "bearer-secret"} {
		var raw string
		require.NoError(t, db.Raw("SELECT auth_config FROM mcp_services WHERE id = ?", id).Scan(&raw).Error)
		require.NotContains(t, raw, secret, id)
	}
	require.Equal(t, "chat-secret", loadBuiltinServiceRow(t, db, "team-chat").AuthConfig.ClientSecret)
	require.Equal(t, "bearer-secret", loadBuiltinServiceRow(t, db, "static-bearer").AuthConfig.Token)

	// Re-encryption uses a fresh nonce; the decrypted comparison still sees
	// no change.
	require.NoError(t, LoadBuiltinServices(context.Background(), db, dir))
	require.NotEqual(t, 2099, loadBuiltinServiceRow(t, db, "team-chat").UpdatedAt.Year())
	require.NotEqual(t, 2099, loadBuiltinServiceRow(t, db, "static-bearer").UpdatedAt.Year())
}

func TestLoadBuiltinServicesScopesFromAList(t *testing.T) {
	setBuiltinServicesTestEnv(t)
	db := setupBuiltinServicesDB(t)
	dir := writeBuiltinServicesYAML(t, `
builtin_mcp_services:
  - id: scope-list
    name: List
    url: https://list.example.test/mcp
    auth:
      type: oauth
      scopes: [a, "b c", "${T_UNSET_SCOPE}"]
`)
	require.NoError(t, LoadBuiltinServices(context.Background(), db, dir))
	row := loadBuiltinServiceRow(t, db, "scope-list")
	require.NotNil(t, row)
	require.Equal(t, types.MCPTransportHTTPStreamable, row.TransportType)
	require.Equal(t, []string{"a", "b", "c"}, row.AuthConfig.Scopes)
}

func TestLoadBuiltinServicesSkipsInvalidEntries(t *testing.T) {
	setBuiltinServicesTestEnv(t)
	db := setupBuiltinServicesDB(t)
	dir := writeBuiltinServicesYAML(t, `
builtin_mcp_services:
  - id: unresolved-url
    name: A
    url: ${T_NOT_SET_ANYWHERE}
  - id: stdio
    name: B
    transport: stdio
    url: https://b.example.test/mcp
  - id: ssrf-blocked
    name: C
    url: https://blocked.example.test/mcp
  - id: secret-without-client
    name: D
    url: https://d.example.test/mcp
    auth: { type: oauth, client_secret: oops }
  - id: this-id-is-far-too-long-for-the-varchar-36-column
    name: E
    url: https://e.example.test/mcp
  - id: Bad_ID
    name: G
    url: https://g.example.test/mcp
  - id: unknown-transport
    name: H
    transport: websocket
    url: https://h.example.test/mcp
  - id: unknown-auth
    name: I
    url: https://i.example.test/mcp
    auth: { type: basic }
  - id: empty-key
    name: J
    url: https://j.example.test/mcp
    auth: { type: api_key, api_key: "${T_NOT_SET_ANYWHERE}" }
  - id: empty-token
    name: K
    url: https://k.example.test/mcp
    auth: { type: bearer }
  - id: no-name
    url: https://l.example.test/mcp
  - id: ok
    name: F
    url: https://f.example.test/mcp
  - id: ok
    name: Duplicate id
    url: https://f2.example.test/mcp
  - id: duplicate-name
    name: F
    url: https://f3.example.test/mcp
`)
	require.NoError(t, LoadBuiltinServices(context.Background(), db, dir))
	for _, id := range []string{
		"unresolved-url", "stdio", "ssrf-blocked", "secret-without-client",
		"this-id-is-far-too-long-for-the-varchar-36-column", "Bad_ID", "unknown-transport",
		"unknown-auth", "empty-key", "empty-token", "no-name", "duplicate-name",
	} {
		require.Nil(t, loadBuiltinServiceRow(t, db, id), id)
	}
	ok := loadBuiltinServiceRow(t, db, "ok")
	require.NotNil(t, ok)
	require.Equal(t, "F", ok.Name, "the first entry with an id wins")
}

func TestLoadBuiltinServicesLeavesUnresolvedEntriesAndManualRowsAlone(t *testing.T) {
	setBuiltinServicesTestEnv(t)
	db := setupBuiltinServicesDB(t)
	dir := writeBuiltinServicesYAML(t, builtinServicesTestYAML)
	ctx := context.Background()
	manualURL := "https://manual.example.test/mcp"
	require.NoError(t, db.Create(&types.MCPService{
		ID: "docs-search", TenantID: 5, Name: "Hand-made", TransportType: types.MCPTransportSSE, URL: &manualURL,
	}).Error)

	require.NoError(t, LoadBuiltinServices(ctx, db, dir))
	manual := loadBuiltinServiceRow(t, db, "docs-search")
	require.Equal(t, "Hand-made", manual.Name, "a row not managed by the YAML is preserved")
	require.Equal(t, uint64(5), manual.TenantID)

	// The URL variable disappears: the entry is skipped and its row is
	// neither changed nor disabled.
	t.Setenv("T_CHAT_URL", "")
	require.NoError(t, LoadBuiltinServices(ctx, db, dir))
	chat := loadBuiltinServiceRow(t, db, "team-chat")
	require.True(t, chat.Enabled)
	require.Equal(t, "https://chat-mcp.example.test/mcp", *chat.URL)
	require.NotEqual(t, 2099, chat.UpdatedAt.Year())
}

func TestLoadBuiltinServicesDisablesRemovedEntriesAndRevivesThem(t *testing.T) {
	setBuiltinServicesTestEnv(t)
	db := setupBuiltinServicesDB(t)
	ctx := context.Background()
	dir := writeBuiltinServicesYAML(t, builtinServicesTestYAML)
	require.NoError(t, LoadBuiltinServices(ctx, db, dir))
	require.NoError(t, db.Create(&types.MCPOAuthClient{TenantID: 0, ServiceID: "docs-search", ClientID: "dcr"}).Error)

	onlyChat := writeBuiltinServicesYAML(t, "\nbuiltin_mcp_services:"+teamChatEntry)
	require.NoError(t, LoadBuiltinServices(ctx, db, onlyChat))
	docs := loadBuiltinServiceRow(t, db, "docs-search")
	require.NotNil(t, docs, "a removed entry is disabled, not deleted")
	require.False(t, docs.Enabled)
	var clients int64
	require.NoError(t, db.Model(&types.MCPOAuthClient{}).Where("service_id = ?", "docs-search").Count(&clients).Error)
	require.EqualValues(t, 1, clients, "disabling keeps the registration")

	require.NoError(t, LoadBuiltinServices(ctx, db, dir))
	require.True(t, loadBuiltinServiceRow(t, db, "docs-search").Enabled, "re-adding the entry re-enables it")

	// A soft-deleted built-in row is revived.
	require.NoError(t, db.Where("id = ?", "docs-search").Delete(&types.MCPService{}).Error)
	require.NoError(t, LoadBuiltinServices(ctx, db, dir))
	require.False(t, loadBuiltinServiceRow(t, db, "docs-search").DeletedAt.Valid)
}

func TestLoadBuiltinServicesResetsTheRegisteredClientWhenTheServerChanges(t *testing.T) {
	setBuiltinServicesTestEnv(t)
	db := setupBuiltinServicesDB(t)
	ctx := context.Background()
	dir := writeBuiltinServicesYAML(t, builtinServicesTestYAML)
	require.NoError(t, LoadBuiltinServices(ctx, db, dir))
	require.NoError(t, db.Create(&types.MCPOAuthClient{TenantID: 0, ServiceID: "docs-search", ClientID: "dcr"}).Error)

	count := func() int64 {
		var n int64
		require.NoError(t, db.Model(&types.MCPOAuthClient{}).
			Where("tenant_id = 0 AND service_id = ?", "docs-search").Count(&n).Error)
		return n
	}
	// A change that keeps the server leaves the registration.
	t.Setenv("T_DOCS_SCOPES", "read")
	require.NoError(t, LoadBuiltinServices(ctx, db, dir))
	require.EqualValues(t, 1, count())

	t.Setenv("T_DOCS_URL", "https://docs-new.example.test/mcp")
	require.NoError(t, LoadBuiltinServices(ctx, db, dir))
	require.EqualValues(t, 0, count(), "a new server needs a new registration")
}

func TestLoadBuiltinServicesMissingFileIsANoOp(t *testing.T) {
	t.Setenv("BUILTIN_MCP_CONFIG", "")
	db := setupBuiltinServicesDB(t)
	url := "https://x.example.test/mcp"
	require.NoError(t, db.Create(&types.MCPService{
		ID: "existing", Name: "X", TransportType: types.MCPTransportSSE, URL: &url,
		Enabled: true, IsBuiltin: true, ManagedBy: BuiltinServicesManagedBy, UpdatedAt: time.Now(),
	}).Error)
	require.NoError(t, LoadBuiltinServices(context.Background(), db, t.TempDir()))
	require.True(t, loadBuiltinServiceRow(t, db, "existing").Enabled)

	// A directory in place of the file is a no-op as well.
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "builtin_mcp.yaml"), 0o755))
	require.NoError(t, LoadBuiltinServices(context.Background(), db, dir))
	require.True(t, loadBuiltinServiceRow(t, db, "existing").Enabled)
}

func TestLoadBuiltinServicesDistinguishesMissingAndEmptyLists(t *testing.T) {
	setBuiltinServicesTestEnv(t)
	for _, tc := range []struct {
		name        string
		yaml        string
		wantEnabled bool
	}{
		{name: "blank file", wantEnabled: true},
		{name: "comments only", yaml: "# Built-in MCP services\n", wantEnabled: true},
		{name: "missing list", yaml: "other: true\n", wantEnabled: true},
		{name: "null list", yaml: "builtin_mcp_services: null\n", wantEnabled: true},
		{name: "explicit empty list", yaml: "builtin_mcp_services: []\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupBuiltinServicesDB(t)
			dir := writeBuiltinServicesYAML(t, "builtin_mcp_services:"+teamChatEntry)
			require.NoError(t, LoadBuiltinServices(t.Context(), db, dir))
			require.True(t, loadBuiltinServiceRow(t, db, "team-chat").Enabled)

			manualURL := "https://manual.example.test/mcp"
			require.NoError(t, db.Create(&types.MCPService{
				ID: "manual", Name: "Manually provisioned", URL: &manualURL,
				TransportType: types.MCPTransportSSE, Enabled: true, IsBuiltin: true,
			}).Error)

			require.NoError(t, LoadBuiltinServices(t.Context(), db, writeBuiltinServicesYAML(t, tc.yaml)))
			require.Equal(t, tc.wantEnabled, loadBuiltinServiceRow(t, db, "team-chat").Enabled)
			require.True(t, loadBuiltinServiceRow(t, db, "manual").Enabled)
		})
	}
}

func TestLoadBuiltinServicesHonoursTheConfigEnv(t *testing.T) {
	setBuiltinServicesTestEnv(t)
	db := setupBuiltinServicesDB(t)
	dir := writeBuiltinServicesYAML(t, builtinServicesTestYAML)
	t.Setenv("BUILTIN_MCP_CONFIG", filepath.Join(dir, "builtin_mcp.yaml"))
	require.NoError(t, LoadBuiltinServices(context.Background(), db, t.TempDir()))
	require.NotNil(t, loadBuiltinServiceRow(t, db, "team-chat"))
}
