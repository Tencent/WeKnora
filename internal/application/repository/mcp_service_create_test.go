package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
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

func TestCreateDisabledMCPServiceWithExistingPostgresDefault(t *testing.T) {
	db := syncdb.Open(t, "postgres")
	var database string
	require.NoError(t, db.Raw("SELECT current_database()").Scan(&database).Error)
	require.Equal(t, "weknora_evaluation_dataset_test", database)
	require.NoError(t, db.AutoMigrate(&types.MCPService{}))
	// Deployed schemas retain their historical SQL default. Explicit Go false
	// must be inserted, independently of that default; no migration is required.
	require.NoError(t, db.Exec("ALTER TABLE mcp_services ALTER COLUMN enabled SET DEFAULT true").Error)
	ctx := context.Background()
	repo := NewMCPServiceRepository(db)
	var enabledID string
	for _, item := range []struct {
		name    string
		tenant  uint64
		enabled bool
	}{
		{"disabled", 1, false}, {"enabled", 1, true}, {"other-tenant", 2, true},
	} {
		service := &types.MCPService{
			TenantID: item.tenant, Name: item.name, Enabled: item.enabled, TransportType: types.MCPTransportSSE,
		}
		require.NoError(t, repo.Create(ctx, service))
		stored, err := repo.GetByID(ctx, item.tenant, service.ID)
		require.NoError(t, err)
		require.NotNil(t, stored)
		require.Equal(t, item.enabled, stored.Enabled)
		if item.name == "enabled" {
			enabledID = service.ID
		}
	}
	visible, err := repo.ListEnabled(ctx, 1)
	require.NoError(t, err)
	require.Len(t, visible, 1)
	require.Equal(t, enabledID, visible[0].ID)
}
