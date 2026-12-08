package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type credentialValidationConnector struct {
	deletedItemConnector
	validate func(*types.DataSourceConfig) error
}

func (c credentialValidationConnector) Validate(_ context.Context, cfg *types.DataSourceConfig) error {
	return c.validate(cfg)
}

func TestDataSourceCredentialsPreserveConcurrentSettingsAndState(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", "0123456789abcdef0123456789abcdef")
	t.Run("sqlite", func(t *testing.T) {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		require.NoError(t, err)
		testDataSourceCredentialUpdates(t, db)
	})
	t.Run("postgres", func(t *testing.T) {
		dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("set WEKNORA_REPOSITORY_TEST_POSTGRES_DSN to a disposable PostgreSQL database")
		}
		admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
		require.NoError(t, err)
		adminDB, err := admin.DB()
		require.NoError(t, err)
		schema := "datasource_credentials_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
		t.Cleanup(func() {
			require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
			require.NoError(t, adminDB.Close())
		})
		separator := " "
		if strings.Contains(dsn, "://") {
			separator = "?"
			if strings.Contains(dsn, "?") {
				separator = "&"
			}
		}
		db, err := gorm.Open(postgres.Open(dsn+separator+"search_path="+schema), &gorm.Config{})
		require.NoError(t, err)
		testDataSourceCredentialUpdates(t, db)
	})
}

func testDataSourceCredentialUpdates(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := t.Context()
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.DataSource{}))

	repo := repository.NewDataSourceRepository(db)
	registry := datasource.NewConnectorRegistry()
	scheduler := datasource.NewScheduler(repo, nil, nil)
	svc := NewDataSourceService(repo, nil, nil, nil, nil, registry, scheduler, nil, nil, nil)
	seedConfig, err := (&types.DataSourceConfig{
		Type: deletedItemConnectorType, ResourceIDs: []string{"old"},
		Credentials: map[string]interface{}{"token": "initial-token"},
	}).ToJSON()
	require.NoError(t, err)
	seed := &types.DataSource{
		ID: "source", TenantID: 7, KnowledgeBaseID: "kb", Type: deletedItemConnectorType,
		SyncSchedule: "0 0 */4 * * *", Status: types.DataSourceStatusActive, Config: seedConfig,
		LastSyncCursor: types.JSON(`{"cursor":"before"}`),
	}
	require.NoError(t, repo.Create(ctx, seed))
	now := time.Now().UTC().Truncate(time.Second)
	validations := map[string]int{}
	connector := credentialValidationConnector{validate: func(config *types.DataSourceConfig) error {
		token, _ := config.Credentials["token"].(string)
		validations[token]++
		switch token {
		case "new-token":
			// Interleave a settings save and a worker checkpoint while the
			// credential replacement is waiting on validation.
			before, err := repo.FindByID(ctx, seed.ID)
			require.NoError(t, err)
			after := *before
			after.Config = types.JSON(`{"type":"` + deletedItemConnectorType + `","resource_ids":["new"],"custom_flag":true}`)
			after.SyncSchedule = "0 0 */2 * * *"
			after.SyncDeletions = true
			_, err = svc.PatchDataSourceSyncSettings(ctx, before, &after, []string{"config", "sync_schedule", "sync_deletions"})
			require.NoError(t, err)
			after.Status = types.DataSourceStatusError
			after.ErrorMessage = "sync checkpoint error"
			after.LastSyncAt = &now
			after.LastSyncCursor = types.JSON(`{"cursor":"during-validation"}`)
			after.LastSyncResult = types.JSON(`{"added":3}`)
			require.NoError(t, repo.UpdateSyncState(ctx, &after))
		case "stale-token":
			// A second credential writer changes the same field first.
			_, err := svc.UpdateDataSourceCredentials(ctx, seed.ID, map[string]interface{}{"token": "winner-token"})
			require.NoError(t, err)
		case "invalid-token":
			return errors.New("invalid token")
		}
		return nil
	}}
	require.NoError(t, registry.Register(connector))

	updated, err := svc.UpdateDataSourceCredentials(ctx, seed.ID, map[string]interface{}{"token": "new-token"})
	require.NoError(t, err)
	config, err := updated.ParseConfig()
	require.NoError(t, err)
	require.Equal(t, "new-token", config.Credentials["token"])
	require.NotContains(t, string(updated.Config), "new-token")
	require.Contains(t, string(updated.Config), "custom_flag")
	require.Equal(t, []string{"new"}, config.ResourceIDs)
	require.Equal(t, "0 0 */2 * * *", updated.SyncSchedule)
	require.True(t, updated.SyncDeletions)
	require.Equal(t, types.DataSourceStatusError, updated.Status)
	require.Equal(t, "sync checkpoint error", updated.ErrorMessage)
	require.True(t, now.Equal(*updated.LastSyncAt))
	require.JSONEq(t, `{"cursor":"during-validation"}`, string(updated.LastSyncCursor))
	require.JSONEq(t, `{"added":3}`, string(updated.LastSyncResult))

	_, err = svc.UpdateDataSourceCredentials(ctx, seed.ID, map[string]interface{}{"token": "new-token"})
	require.NoError(t, err)
	require.Equal(t, 1, validations["new-token"], "identical credentials should not connect again")
	_, err = svc.UpdateDataSourceCredentials(ctx, seed.ID, map[string]interface{}{"token": "invalid-token"})
	require.ErrorContains(t, err, "invalid token")
	stored, err := repo.FindByID(ctx, seed.ID)
	require.NoError(t, err)
	require.JSONEq(t, string(updated.Config), string(stored.Config))

	_, err = svc.UpdateDataSourceCredentials(ctx, seed.ID, map[string]interface{}{"token": "stale-token"})
	require.ErrorIs(t, err, types.ErrDataSourceSettingsConflict)
	stored, err = repo.FindByID(ctx, seed.ID)
	require.NoError(t, err)
	config, err = stored.ParseConfig()
	require.NoError(t, err)
	require.Equal(t, "winner-token", config.Credentials["token"])

	require.NoError(t, svc.ClearDataSourceCredentials(ctx, seed.ID))
	require.NoError(t, svc.ClearDataSourceCredentials(ctx, seed.ID))
	stored, err = repo.FindByID(ctx, seed.ID)
	require.NoError(t, err)
	config, err = stored.ParseConfig()
	require.NoError(t, err)
	require.Empty(t, config.Credentials)
	require.Equal(t, []string{"new"}, config.ResourceIDs)
	require.Equal(t, updated.SyncSchedule, stored.SyncSchedule)
	require.JSONEq(t, string(updated.LastSyncCursor), string(stored.LastSyncCursor))
}
