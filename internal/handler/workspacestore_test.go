package handler

import (
	"context"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupBindTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Tenant{}, &types.KnowledgeBase{}, &types.Chunk{}))
	require.NoError(t, db.Create(&types.Tenant{ID: 7}).Error)
	require.NoError(t, db.Create(&types.Tenant{ID: 8}).Error)
	return db
}

func bindTestConfig() types.ConnectionConfig {
	return types.ConnectionConfig{Addr: "10.0.0.5:5432", Database: "weknora_chunks", Username: "u"}
}

func bindOnce(t *testing.T, h *WorkspaceStoreHandler, db *gorm.DB, tenantID uint64, cfg types.ConnectionConfig) error {
	t.Helper()
	return db.Transaction(func(tx *gorm.DB) error {
		return h.bindLocked(context.Background(), tx, tenantID, cfg)
	})
}

func requireStoreError(t *testing.T, err error, code apperrors.ErrorCode) {
	t.Helper()
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, code, appErr.Code)
}

func TestBindLockedAllowsOnlyUndecidedWorkspace(t *testing.T) {
	db := setupBindTestDB(t)
	h := &WorkspaceStoreHandler{db: db}
	cfg := bindTestConfig()

	require.NoError(t, bindOnce(t, h, db, 7, cfg))
	var tenant types.Tenant
	require.NoError(t, db.First(&tenant, 7).Error)
	require.Equal(t, cfg.Addr, tenant.WorkspaceStoreConfig.Addr)
	require.NotNil(t, tenant.DataStoreMode)
	require.Equal(t, types.DataStoreDedicated, *tenant.DataStoreMode)

	// A second bind is refused: the decision is irreversible (R3).
	requireStoreError(t, bindOnce(t, h, db, 7, cfg), apperrors.ErrWorkspaceStoreAlreadyDedicated)
}

func TestBindLockedRejectsClosedWindow(t *testing.T) {
	db := setupBindTestDB(t)
	h := &WorkspaceStoreHandler{db: db}
	require.NoError(t, db.Model(&types.Tenant{}).Where("id = ?", 7).
		Update("data_store_mode", types.DataStorePrimary).Error)

	err := bindOnce(t, h, db, 7, bindTestConfig())
	requireStoreError(t, err, apperrors.ErrWorkspaceStoreWindowClosed)
}

func TestBindLockedRejectsDuplicateEndpoint(t *testing.T) {
	db := setupBindTestDB(t)
	h := &WorkspaceStoreHandler{db: db}
	cfg := bindTestConfig()
	require.NoError(t, bindOnce(t, h, db, 7, cfg))

	err := bindOnce(t, h, db, 8, cfg)
	requireStoreError(t, err, apperrors.ErrWorkspaceStoreProbeFailed)
}

func TestBindLockedIgnoresNonDataPlaneTables(t *testing.T) {
	db := setupBindTestDB(t)
	h := &WorkspaceStoreHandler{db: db}
	// Sessions (and every other tenant-scoped table outside the content
	// plane) stay in the primary DB, so pre-existing rows must not close the
	// binding window. This is what makes "before the first KB" workable.
	require.NoError(t, db.Exec(`CREATE TABLE sessions (id TEXT PRIMARY KEY, tenant_id INTEGER)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO sessions (id, tenant_id) VALUES ('s1', 7)`).Error)
	kb := &types.KnowledgeBase{ID: uuid.NewString(), TenantID: 8, Name: "kb"}
	require.NoError(t, db.Create(kb).Error)

	require.NoError(t, bindOnce(t, h, db, 7, bindTestConfig()))
}

func TestBindLockedRejectsUnknownWorkspace(t *testing.T) {
	db := setupBindTestDB(t)
	h := &WorkspaceStoreHandler{db: db}
	err := bindOnce(t, h, db, 99999, bindTestConfig())
	require.ErrorContains(t, err, "workspace not found")
}

func TestTerminalBindVerdictCodes(t *testing.T) {
	require.Nil(t, terminalBindVerdict(nil))
	dedicated := types.DataStoreDedicated
	primary := types.DataStorePrimary
	require.Equal(t, apperrors.ErrWorkspaceStoreAlreadyDedicated,
		terminalBindVerdict(&dedicated).Code)
	require.Equal(t, apperrors.ErrWorkspaceStoreWindowClosed,
		terminalBindVerdict(&primary).Code)
}

func TestDataStoreModeView(t *testing.T) {
	require.Equal(t, UndecidedDataStoreMode, dataStoreModeView(&types.Tenant{}))
	mode := types.DataStoreDedicated
	require.Equal(t, types.DataStoreDedicated, dataStoreModeView(&types.Tenant{DataStoreMode: &mode}))
}
