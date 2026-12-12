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
	svc.AuthConfig = &types.MCPAuthConfig{}
	token := &types.MCPOAuthToken{
		TenantID: 7, ServiceID: svc.ID, UserID: "user", PrincipalID: "user", PrincipalType: "user",
	}
	require.NoError(t, db.Create(token).Error)
	require.ErrorIs(t, repo.Update(ctx, svc), types.ErrMCPOAuthEndpointMove)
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
