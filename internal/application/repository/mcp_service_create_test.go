package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestCreateMCPServicePreservesEnabledState(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
	}{
		{name: "disabled", enabled: false},
		{name: "enabled", enabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			require.NoError(t, db.AutoMigrate(&types.MCPService{}))
			repo := &mcpServiceRepository{db: db}
			service := &types.MCPService{
				TenantID:      1,
				Name:          "test",
				Enabled:       tc.enabled,
				TransportType: types.MCPTransportSSE,
			}
			require.NoError(t, repo.Create(context.Background(), service))
			require.Equal(t, tc.enabled, service.Enabled)
			stored, err := repo.GetByID(context.Background(), 1, service.ID)
			require.NoError(t, err)
			require.Equal(t, tc.enabled, stored.Enabled)
		})
	}
}

func TestMCPServiceStaleEditCannotRestoreRevokedMapping(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			_, db := newSessionSecretTestRepo(t, backend)
			require.NoError(t, db.AutoMigrate(&types.MCPService{}))
			repo := NewMCPServiceRepository(db)
			ctx := t.Context()
			svc := &types.MCPService{
				TenantID: 7, Name: "test", TransportType: types.MCPTransportSSE,
				AuthConfig: &types.MCPAuthConfig{DynamicHeaders: []types.MCPDynamicHeader{{
					Header: "X-Scope", Source: types.MCPDynamicHeaderSourceSessionSecret, Name: "scope",
				}}},
			}
			require.NoError(t, repo.Create(ctx, svc))
			stale, err := repo.GetByID(ctx, svc.TenantID, svc.ID)
			require.NoError(t, err)
			current, err := repo.GetByID(ctx, svc.TenantID, svc.ID)
			require.NoError(t, err)
			current.AuthConfig.DynamicHeaders = nil
			require.NoError(t, repo.Update(ctx, current))
			stale.Description = "edited against the old row"
			require.ErrorIs(t, repo.Update(ctx, stale), types.ErrMCPServiceChanged)
			current.Description = "updated after revocation"
			require.NoError(t, repo.Update(ctx, current))
			got, err := repo.GetByID(ctx, svc.TenantID, svc.ID)
			require.NoError(t, err)
			require.Equal(t, current.Description, got.Description)
			require.Empty(t, got.AuthConfig.DynamicHeaders)
		})
	}
}

func TestMCPServiceMoveChecksPersistedCredentials(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.MCPService{}, &types.MCPOAuthClient{}, &types.MCPOAuthToken{}))
	repo := &mcpServiceRepository{db: db}
	before, after := "https://first.example", "https://second.example"
	svc := &types.MCPService{
		TenantID: 7, Name: "test", TransportType: types.MCPTransportSSE, URL: &before,
		Headers: types.MCPHeaders{"X-Key": "old"}, AuthConfig: &types.MCPAuthConfig{APIKey: "old"},
	}
	require.NoError(t, repo.Create(ctx, svc))
	stale := *svc
	svc.URL = &after
	require.Error(t, repo.Update(ctx, svc))
	svc.Headers = types.MCPHeaders{}
	svc.AuthConfig = &types.MCPAuthConfig{DynamicHeaders: []types.MCPDynamicHeader{{
		Header: "X-Scope", Source: types.MCPDynamicHeaderSourceSessionSecret, Name: "scope",
	}}}
	require.Error(t, repo.Update(ctx, svc), "a stale edit must not move a session secret mapping")
	svc.AuthConfig = &types.MCPAuthConfig{}
	token := &types.MCPOAuthToken{
		TenantID: 7, ServiceID: svc.ID, UserID: "user", PrincipalID: "user", PrincipalType: "user",
	}
	require.NoError(t, db.Create(token).Error)
	require.ErrorIs(t, repo.Update(ctx, svc), types.ErrMCPOAuthEndpointMove)
	svc.URL = &before
	svc.AuthConfig.AuthServerMetadataURL = "https://issuer.example"
	require.ErrorIs(t, repo.Update(ctx, svc), types.ErrMCPOAuthEndpointMove, "a previous grant still binds its issuer")
	svc.AuthConfig.AuthServerMetadataURL = ""
	svc.URL = &after
	require.NoError(t, db.Delete(token).Error)
	client := &types.MCPOAuthClient{TenantID: 7, ServiceID: svc.ID, ClientID: "client"}
	require.NoError(t, db.Create(client).Error)
	require.ErrorIs(t, repo.Update(ctx, svc), types.ErrMCPOAuthEndpointMove)
	require.NoError(t, db.Delete(client).Error)
	require.NoError(t, repo.Update(ctx, svc))
	require.Error(t, repo.Update(ctx, &stale))
	got, err := repo.GetByID(ctx, 7, svc.ID)
	require.NoError(t, err)
	require.Equal(t, after, *got.URL)
	require.Empty(t, got.Headers)
	require.Empty(t, got.AuthConfig.APIKey)
}

func TestMCPServiceMetadataMoveChecksStoredIdentity(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.MCPService{}, &types.MCPOAuthClient{}, &types.MCPOAuthToken{}))
	repo := &mcpServiceRepository{db: db}
	svc := &types.MCPService{
		TenantID: 7, Name: "test", TransportType: types.MCPTransportSSE,
		AuthConfig: &types.MCPAuthConfig{
			AuthType: types.MCPAuthOAuth, ClientSecret: "stored", AuthServerMetadataURL: "https://issuer.example",
		},
	}
	require.NoError(t, repo.Create(ctx, svc))
	require.NoError(t, repo.Update(ctx, svc))
	for _, next := range []string{"https://new.example", ""} {
		svc.AuthConfig.AuthServerMetadataURL = next
		require.ErrorIs(t, repo.Update(ctx, svc), types.ErrMCPOAuthEndpointMove)
	}
	stored, err := repo.GetByID(ctx, 7, svc.ID)
	require.NoError(t, err)
	require.Equal(t, "https://issuer.example", stored.AuthConfig.AuthServerMetadataURL)
}
