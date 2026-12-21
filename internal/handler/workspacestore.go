package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/chunkid"
	"github.com/Tencent/WeKnora/internal/database"
	"github.com/Tencent/WeKnora/internal/database/dialect"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// WorkspaceStoreHandler binds a workspace-owned PostgreSQL instance for the
// knowledge content plane (chunks, chunk_revisions, chunk_images, embeddings).
// Binding is an admin operation (workspace Admin+ or system admin, enforced
// by the router): it creates outbound database connections and runs DDL
// against an admin-supplied address.
type WorkspaceStoreHandler struct {
	db *gorm.DB
}

// NewWorkspaceStoreHandler creates the handler.
func NewWorkspaceStoreHandler(db *gorm.DB) *WorkspaceStoreHandler {
	return &WorkspaceStoreHandler{db: db}
}

// WorkspaceStoreRequest is the binding payload. Addr is host or host:port; the
// password is AES-GCM encrypted at rest by ConnectionConfig.Value.
type WorkspaceStoreRequest struct {
	Addr     string `json:"addr" binding:"required"`
	Username string `json:"username" binding:"required"`
	Password string `json:"password"`
	Database string `json:"database" binding:"required"`
	SSLMode  string `json:"ssl_mode"`
}

// UndecidedDataStoreMode is the view value for a workspace whose data-store
// decision has not been made yet (no knowledge base created, no store bound).
const UndecidedDataStoreMode = "undecided"

type workspaceStoreView struct {
	Bound   bool                   `json:"bound"`
	Mode    string                 `json:"mode"`
	CanBind bool                   `json:"can_bind"`
	Config  types.ConnectionConfig `json:"config,omitempty"`
}

func dataStoreModeView(tenant *types.Tenant) string {
	if tenant.DataStoreMode == nil {
		return UndecidedDataStoreMode
	}
	return *tenant.DataStoreMode
}

// Get returns the current binding with sensitive fields masked.
func (h *WorkspaceStoreHandler) Get(c *gin.Context) {
	tenantID, ok := h.tenantID(c)
	if !ok {
		return
	}
	var tenant types.Tenant
	if err := h.db.WithContext(c.Request.Context()).
		Where("id = ? AND deleted_at IS NULL", tenantID).Take(&tenant).Error; err != nil {
		c.Error(apperrors.NewNotFoundError("workspace not found"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": workspaceStoreView{
		Bound:   tenant.WorkspaceStoreConfig.Addr != "",
		Mode:    dataStoreModeView(&tenant),
		CanBind: tenant.DataStoreMode == nil,
		Config:  tenant.WorkspaceStoreConfig.MaskSensitiveFields(),
	}})
}

// Bind prepares and persists a dedicated workspace store. This is a one-way
// decision: chunk IDs encode the owning workspace, so moving existing rows
// between stores would invalidate every reference to them. Only a workspace
// whose data_store_mode is still undecided (never created a knowledge base)
// can be bound; there is no unbind or reverse migration.
func (h *WorkspaceStoreHandler) Bind(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID, ok := h.tenantID(c)
	if !ok {
		return
	}
	if tenantID > chunkid.MaxTenantID() {
		c.Error(apperrors.NewBadRequestError("workspace id exceeds the encodable chunk ID range"))
		return
	}
	var req WorkspaceStoreRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.Error(apperrors.NewBadRequestError(err.Error()))
		return
	}
	if !dialect.IsPostgres(h.db) {
		c.Error(apperrors.NewBadRequestError("a dedicated workspace store requires a PostgreSQL primary database"))
		return
	}

	// Reject a terminal decision before opening any outbound connection.
	mode, err := h.dataStoreMode(ctx, tenantID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.Error(apperrors.NewNotFoundError("workspace not found"))
		} else {
			logger.Errorf(ctx, "[workspacestore] failed to load data-store state for tenant %d: %v", tenantID, err)
			c.Error(apperrors.NewInternalServerError("failed to load workspace data-store state"))
		}
		return
	}
	if verdict := terminalBindVerdict(mode); verdict != nil {
		c.Error(verdict)
		return
	}

	cfg := types.ConnectionConfig{
		Addr:     strings.TrimSpace(req.Addr),
		Username: strings.TrimSpace(req.Username),
		Password: req.Password,
		Database: strings.TrimSpace(req.Database),
		SSLMode:  strings.TrimSpace(req.SSLMode),
	}

	// Outbound probes and DDL stay outside the tenant-row transaction so a
	// slow remote host cannot hold the lock. Failure here leaves no trace in
	// the primary database and the workspace stays undecided, so retrying is
	// allowed (it is not a "change" to the decision). The store must host the
	// retrieval index itself: an empty workspace has no KB that could be bound
	// to an external vector store yet.
	prepareCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	_, err = database.PrepareWorkspaceStore(prepareCtx, cfg, true)
	if err != nil {
		logger.Warnf(ctx, "[workspacestore] preparation failed for tenant %d: %v", tenantID, err)
		message := "workspace store preparation failed"
		if errors.Is(err, database.ErrWorkspaceStoreRetrievalMissing) {
			message = "workspace store lacks retrieval capabilities"
		}
		c.Error(apperrors.NewWorkspaceStoreError(apperrors.ErrWorkspaceStoreProbeFailed,
			fmt.Sprintf("%s: %v", message, err)))
		return
	}

	if err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return h.bindLocked(ctx, tx, tenantID, cfg)
	}); err != nil {
		c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": workspaceStoreView{
			Bound:  true,
			Mode:   types.DataStoreDedicated,
			Config: cfg.MaskSensitiveFields(),
		},
	})
}

// terminalBindVerdict maps a terminal data-store mode to the typed error that
// enforces the one-way rule at the API layer, not just in the UI.
func terminalBindVerdict(mode *string) *apperrors.AppError {
	if mode == nil {
		return nil
	}
	if *mode == types.DataStoreDedicated {
		return apperrors.NewWorkspaceStoreError(apperrors.ErrWorkspaceStoreAlreadyDedicated,
			"workspace already has a dedicated data store; the decision is irreversible")
	}
	return apperrors.NewWorkspaceStoreError(apperrors.ErrWorkspaceStoreWindowClosed,
		"workspace already created a knowledge base; the data-store window is closed")
}

func (h *WorkspaceStoreHandler) dataStoreMode(ctx context.Context, tenantID uint64) (*string, error) {
	var tenant types.Tenant
	if err := h.db.WithContext(ctx).Model(&types.Tenant{}).
		Select("id, data_store_mode").
		Where("id = ? AND deleted_at IS NULL", tenantID).Take(&tenant).Error; err != nil {
		return nil, err
	}
	return tenant.DataStoreMode, nil
}

func (h *WorkspaceStoreHandler) tenantID(c *gin.Context) (uint64, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.Error(apperrors.NewBadRequestError("invalid workspace id"))
		return 0, false
	}
	return id, true
}

// bindLocked commits the one-way decision with a compare-and-swap on the
// tenant row. Both this UPDATE and the knowledge-base create path's seal
// UPDATE take the same row lock, so exactly one of them can win. No KB/chunk
// counting is needed: data_store_mode is the authoritative record of whether
// a knowledge base ever existed, including deleted ones.
func (h *WorkspaceStoreHandler) bindLocked(
	ctx context.Context, tx *gorm.DB, tenantID uint64, cfg types.ConnectionConfig,
) error {
	var tenant types.Tenant
	if err := tx.WithContext(ctx).Where("id = ? AND deleted_at IS NULL", tenantID).
		Take(&tenant).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.NewNotFoundError("workspace not found")
		}
		return fmt.Errorf("load workspace: %w", err)
	}
	if verdict := terminalBindVerdict(tenant.DataStoreMode); verdict != nil {
		return verdict
	}

	// One physical database must not serve two workspaces: otherwise taking
	// one store offline would affect another workspace. This is a best-effort
	// guard over the admin-supplied endpoint string; the terminal mode CAS is
	// the authoritative serialization for concurrent binds of one workspace.
	var bound []boundStoreConfig
	if err := tx.WithContext(ctx).Table("tenants").
		Select("id, workspace_store_config").
		Where("id <> ? AND workspace_store_config IS NOT NULL AND deleted_at IS NULL", tenantID).
		Scan(&bound).Error; err != nil {
		return fmt.Errorf("check existing workspace store bindings: %w", err)
	}
	for _, b := range bound {
		if b.WorkspaceStoreConfig.Addr == cfg.Addr && b.WorkspaceStoreConfig.Database == cfg.Database {
			return apperrors.NewWorkspaceStoreError(apperrors.ErrWorkspaceStoreProbeFailed,
				fmt.Sprintf("workspace store %s is already bound to workspace %d", cfg.GetEndpoint(), b.ID))
		}
	}

	res := tx.WithContext(ctx).Model(&types.Tenant{}).
		Where("id = ? AND deleted_at IS NULL AND data_store_mode IS NULL", tenantID).
		Updates(map[string]any{
			"workspace_store_config": cfg,
			"data_store_mode":        types.DataStoreDedicated,
		})
	if res.Error != nil {
		return fmt.Errorf("bind workspace data store: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return apperrors.NewWorkspaceStoreError(apperrors.ErrWorkspaceStoreWindowClosed,
			"workspace data-store decision was already made by a concurrent request")
	}
	return nil
}

type boundStoreConfig struct {
	ID                   uint64                 `gorm:"column:id"`
	WorkspaceStoreConfig types.ConnectionConfig `gorm:"column:workspace_store_config"`
}
