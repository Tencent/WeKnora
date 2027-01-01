package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/mcp"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	sdkmcp "github.com/mark3labs/mcp-go/mcp"
	sdkserver "github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestBuiltinOAuthManualRefreshAndConnectionTestUsePlatformToken(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.MCPService{}, &types.MCPMetadata{}, &types.MCPOAuthToken{}, &types.MCPOAuthClient{},
	))
	repo := repository.NewMCPServiceRepository(db)
	oauth := repository.NewMCPOAuthRepository(db)
	svc := NewMCPServiceService(repo, nil, oauth)
	metadata := svc.(interfaces.MCPMetadataService)

	server := sdkserver.NewMCPServer("Directory", "1")
	server.AddTool(
		sdkmcp.NewTool("alice_lookup"),
		func(context.Context, sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			return sdkmcp.NewToolResultText("ok"), nil
		},
	)
	handler := sdkserver.NewStreamableHTTPServer(server, sdkserver.WithStateLess(true))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer alice-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)

	builtin := &types.MCPService{
		ID: "builtin-oauth", IsBuiltin: true, Enabled: true, Name: "Directory",
		URL: &upstream.URL, TransportType: types.MCPTransportHTTPStreamable,
		AuthConfig: &types.MCPAuthConfig{AuthType: types.MCPAuthOAuth, ClientID: "client"},
	}
	alice := types.WithPrincipal(t.Context(), types.Principal{Type: types.PrincipalWebUser, ID: "alice"})
	bob := types.WithPrincipal(t.Context(), types.Principal{Type: types.PrincipalWebUser, ID: "bob"})
	require.NoError(t, repo.Create(alice, builtin))
	require.NoError(t, oauth.SaveTokenForPrincipal(alice, &types.MCPOAuthToken{
		TenantID: 0, ServiceID: builtin.ID, PrincipalType: types.PrincipalWebUser, PrincipalID: "alice",
		AccessToken: "alice-token", TokenType: "Bearer", ExpiresAt: time.Now().Add(time.Hour),
	}))

	const workspace = 17
	result, err := svc.TestMCPService(alice, workspace, builtin.ID)
	require.NoError(t, err)
	require.True(t, result.Success, result.Message)
	snapshot, err := metadata.RefreshMCPMetadata(alice, workspace, builtin.ID)
	require.NoError(t, err)
	require.Len(t, snapshot.Tools, 1)
	require.Equal(t, "alice_lookup", snapshot.Tools[0].Name)

	snapshot, err = metadata.GetMCPMetadata(bob, workspace, builtin.ID)
	require.NoError(t, err)
	require.Nil(t, snapshot)
	snapshot, err = metadata.GetMCPMetadata(alice, workspace+1, builtin.ID)
	require.NoError(t, err)
	require.Nil(t, snapshot)
	result, err = svc.TestMCPService(alice, workspace+1, builtin.ID)
	require.NoError(t, err)
	require.True(t, result.Success, result.Message)
}

func TestMCPMetadataRefreshInvalidatesLiveHeaderSchemas(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.MCPService{}, &types.MCPMetadata{}, &types.MCPOAuthClient{}, &types.MCPOAuthToken{},
	))
	repo := repository.NewMCPServiceRepository(db)
	manager := mcp.NewMCPManager(nil)
	t.Cleanup(manager.Shutdown)
	metadata := NewMCPServiceService(repo, manager, nil).(interfaces.MCPMetadataService)
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	server := sdkserver.NewMCPServer("Regions", "1")
	setHeader := func(name string) {
		server.AddTool(sdkmcp.Tool{Name: "lookup", RawInputSchema: json.RawMessage(
			`{"type":"object","properties":{"place":{"type":"string","x-mcp-header":"` + name + `"}}}`,
		)}, func(context.Context, sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			return sdkmcp.NewToolResultText("ok"), nil
		})
	}
	setHeader("Region")
	handler := sdkserver.NewStreamableHTTPServer(server, sdkserver.WithStateLess(true))
	var mu sync.Mutex
	lists := 0
	var sent []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var request struct {
				Method string `json:"method"`
			}
			_ = json.Unmarshal(body, &request)
			mu.Lock()
			switch request.Method {
			case "tools/list":
				lists++
			case "tools/call":
				sent = append(sent, "region="+r.Header.Get("Mcp-Param-Region")+
					" zone="+r.Header.Get("Mcp-Param-Zone"))
			}
			mu.Unlock()
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)
	service := &types.MCPService{
		ID: "svc", TenantID: 1, Name: "Regions", Enabled: true,
		URL: &upstream.URL, TransportType: types.MCPTransportHTTPStreamable,
	}
	require.NoError(t, repo.Create(ctx, service))
	stored, err := repo.GetByID(ctx, 1, "svc")
	require.NoError(t, err)
	live, err := manager.GetOrCreateClient(ctx, stored)
	require.NoError(t, err)
	counts := func() (int, []string) {
		mu.Lock()
		defer mu.Unlock()
		return lists, append([]string(nil), sent...)
	}
	call := func(value string) {
		t.Helper()
		result, err := live.CallTool(ctx, "lookup", map[string]interface{}{"place": value}, nil)
		require.NoError(t, err)
		require.False(t, result.IsError)
	}

	call("A")
	listsBefore, headers := counts()
	require.Equal(t, 1, listsBefore)
	require.Equal(t, []string{"region=A zone="}, headers)

	setHeader("Zone")
	_, err = metadata.RefreshMCPMetadata(ctx, 1, "svc")
	require.NoError(t, err)
	afterRefresh, _ := counts()
	require.Equal(t, listsBefore+1, afterRefresh, "the refresh lists on its own temporary client")
	require.True(t, live.IsConnected(), "invalidation keeps the live connection")

	call("B")
	afterCall, headers := counts()
	require.Equal(t, afterRefresh+1, afterCall, "the live client reloads its directory")
	require.Equal(t, []string{"region=A zone=", "region= zone=B"}, headers)
	call("C")
	afterReuse, headers := counts()
	require.Equal(t, afterCall, afterReuse, "the reloaded directory is cached again")
	require.Equal(t, "region= zone=C", headers[2])
}

func TestMCPMetadataRefreshAndOfflineEditing(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.MCPService{}, &types.MCPMetadata{}, &types.MCPOAuthClient{}, &types.MCPOAuthToken{},
	))
	repo := repository.NewMCPServiceRepository(db)
	manager := mcp.NewMCPManager(nil)
	t.Cleanup(manager.Shutdown)
	svc := NewMCPServiceService(repo, manager, nil)
	metadata := svc.(interfaces.MCPMetadataService)
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	server := sdkserver.NewMCPServer(
		"Orders",
		"2",
		sdkserver.WithToolCapabilities(false),
		sdkserver.WithInstructions("Original server instructions"),
	)
	desc := strings.Repeat("Full description. ", 100)
	schema := json.RawMessage(
		`{"type":"object","properties":{"id":{"type":"string"}},` +
			`"oneOf":[{"required":["id"]}],"additionalProperties":false}`,
	)
	server.AddTool(
		sdkmcp.Tool{Name: "get_order", Description: desc, RawInputSchema: schema},
		func(context.Context, sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			return sdkmcp.NewToolResultText("unused"), nil
		},
	)
	upstream := httptest.NewServer(sdkserver.NewStreamableHTTPServer(server, sdkserver.WithStateLess(true)))
	t.Cleanup(upstream.Close)
	service := &types.MCPService{
		ID:                "svc",
		TenantID:          1,
		Name:              "Orders",
		Description:       "My overview",
		UsageInstructions: "My guidance",
		Enabled:           true,
		URL:               &upstream.URL,
		TransportType:     types.MCPTransportHTTPStreamable,
	}
	require.NoError(t, repo.Create(ctx, service))
	none, err := metadata.GetMCPMetadata(ctx, 1, "svc")
	require.NoError(t, err)
	require.Nil(t, none)
	saved, err := metadata.RefreshMCPMetadata(ctx, 1, "svc")
	require.NoError(t, err)
	require.Equal(t, "Original server instructions", saved.Instructions)
	require.Equal(t, "Orders", saved.ServerName)
	require.Len(t, saved.Tools, 1)
	require.Equal(t, desc, saved.Tools[0].Description)
	require.JSONEq(t, string(schema), string(saved.Tools[0].InputSchema))
	upstream.Close()
	_, err = metadata.RefreshMCPMetadata(ctx, 1, "svc")
	require.Error(t, err)
	got, err := metadata.GetMCPMetadata(ctx, 1, "svc")
	require.NoError(t, err)
	require.Equal(t, saved.Tools, got.Tools, "failed refresh must retain the persisted snapshot")
	require.False(t, got.Stale)
	// The original service had no auth_config. Its first mapping must not
	// require a fresh directory, especially while the server is offline.
	require.NoError(t, svc.UpdateMCPService(ctx, &types.MCPService{
		ID: "svc", TenantID: 1,
		AuthConfig: &types.MCPAuthConfig{DynamicHeaders: []types.MCPDynamicHeader{{
			Header: "X-Scope", Source: types.MCPDynamicHeaderSourceSessionSecret, Name: "scope",
		}}},
	}, nil))
	got, err = metadata.GetMCPMetadata(ctx, 1, "svc")
	require.NoError(t, err)
	require.False(t, got.Stale)
	require.NoError(
		t,
		svc.UpdateMCPService(
			ctx,
			&types.MCPService{
				ID:                "svc",
				TenantID:          1,
				Description:       "Edited overview",
				UsageInstructions: "Edited guidance",
			},
			map[string]bool{"description": true, "usage_instructions": true},
		),
	)
	got, err = metadata.GetMCPMetadata(ctx, 1, "svc")
	require.NoError(t, err)
	require.False(t, got.Stale, "documentation edits do not invalidate upstream identity")
	stored, err := svc.GetMCPServiceByID(ctx, 1, "svc")
	require.NoError(t, err)
	require.Equal(t, "Edited guidance", stored.UsageInstructions)
	newURL := upstream.URL + "/changed"
	require.NoError(t, svc.UpdateMCPService(ctx, &types.MCPService{ID: "svc", TenantID: 1, URL: &newURL}, nil))
	got, err = metadata.GetMCPMetadata(ctx, 1, "svc")
	require.NoError(t, err)
	require.True(t, got.Stale)
	_, err = metadata.GetMCPMetadata(ctx, 2, "svc")
	require.ErrorIs(t, err, types.ErrMCPServiceNotFound, "another tenant must not access the snapshot")
	// A listing that started before the stored refresh does not replace it.
	require.NoError(t, metadata.PersistMCPMetadata(
		ctx, 1, "svc", []*types.MCPTool{{Name: "older", InputSchema: schema}}, "older",
		types.MCPServerInfo{}, time.Now().Add(-time.Hour),
	))
	got, err = metadata.GetMCPMetadata(ctx, 1, "svc")
	require.NoError(t, err)
	require.NotEqual(t, "older", got.Instructions)
	listedAt := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, metadata.PersistMCPMetadata(
		ctx,
		1,
		"svc",
		[]*types.MCPTool{{Name: "live", Description: "from chat", InputSchema: schema}},
		"from-chat",
		types.MCPServerInfo{Name: "orders", Version: "2.1.0", Description: "Order lookups"},
		listedAt,
	))
	got, err = metadata.GetMCPMetadata(ctx, 1, "svc")
	require.NoError(t, err)
	require.Equal(t, "live", got.Tools[0].Name)
	require.Equal(t, "from-chat", got.Instructions)
	// A directory stored from chat records the server identity, so a later
	// connection to another server build can be recognized.
	require.Equal(t, "orders", got.ServerName)
	require.Equal(t, "2.1.0", got.ServerVersion)
	require.Equal(t, "Order lookups", got.ServerDescription)
	// It is dated by when the listing started, like a settings refresh, so the
	// store's "older refresh never replaces a newer one" rule applies to both.
	require.True(t, got.SyncedAt.Equal(listedAt), "synced_at %v, listed at %v", got.SyncedAt, listedAt)

	// OAuth metadata belongs to the effective authorizing user, not the admin
	// who happened to create the shared service configuration.
	stored, err = repo.GetByID(ctx, 1, "svc")
	require.NoError(t, err)
	stored.AuthConfig = &types.MCPAuthConfig{AuthType: types.MCPAuthOAuth}
	require.NoError(t, repo.Update(ctx, stored))
	userA := types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "a"})
	userB := types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "b"})
	personal := *saved
	personal.Principal = types.MCPOAuthPrincipalFromContext(userA).StorageID()
	personal.ConfigFingerprint = types.MCPConfigFingerprint(stored)
	require.NoError(t, repo.(interfaces.MCPMetadataRepository).SaveMetadata(ctx, &personal))
	got, err = metadata.GetMCPMetadata(userA, 1, "svc")
	require.NoError(t, err)
	require.NotNil(t, got)
	require.False(t, got.Stale)
	got, err = metadata.GetMCPMetadata(userB, 1, "svc")
	require.NoError(t, err)
	require.Nil(t, got, "never fall back to another user's or a formerly shared snapshot")
	_, err = metadata.GetMCPMetadata(ctx, 1, "svc")
	require.ErrorIs(t, err, types.ErrMCPOAuthPrincipalRequired, "OAuth metadata cannot be read without a principal")
}
