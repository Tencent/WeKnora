package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

// DataSourceService defines the interface for data source management operations
type DataSourceService interface {
	// CreateDataSource creates a new data source configuration
	CreateDataSource(ctx context.Context, ds *types.DataSource) (*types.DataSource, error)

	// GetDataSource retrieves a data source by ID
	GetDataSource(ctx context.Context, id string) (*types.DataSource, error)

	// ListDataSources lists all data sources for a knowledge base
	ListDataSources(ctx context.Context, kbID string) ([]*types.DataSource, error)

	// ListReusableCredentialSources lists data sources of one connector type
	// across the workspace so creation can reuse their saved credentials.
	ListReusableCredentialSources(ctx context.Context, tenantID uint64, connectorType string) ([]*types.DataSource, error)

	// UpdateDataSource updates an existing data source
	UpdateDataSource(ctx context.Context, ds *types.DataSource) (*types.DataSource, error)

	// PatchDataSourceSyncSettings writes only the selected sync settings.
	PatchDataSourceSyncSettings(
		ctx context.Context,
		before, after *types.DataSource,
		fields []string,
	) (
		*types.DataSource,
		error,
	)
	// DeleteDataSource deletes a data source (soft delete)
	DeleteDataSource(ctx context.Context, id string) error

	// UpdateDataSourceCredentials replaces the connector credential map.
	// DataSource credentials are per-connector atomic — there is no
	// individual-field PUT, the whole map gets replaced. Returns the updated
	// data source so the caller can re-fetch the redacted shape.
	UpdateDataSourceCredentials(
		ctx context.Context, id string, credentials map[string]interface{},
	) (*types.DataSource, error)

	// ClearDataSourceCredentials wipes the connector credential map.
	// Idempotent on already-empty credentials.
	ClearDataSourceCredentials(ctx context.Context, id string) error

	// ValidateConnection tests the connection to an external data source
	ValidateConnection(ctx context.Context, dsID string) error

	// ValidateCredentials tests connectivity using raw credentials without persisting anything.
	// This is used by the frontend "Test Connection" button before creating a data source.
	ValidateCredentials(ctx context.Context, connectorType string, credentials map[string]interface{}) error

	// ListAvailableResources lists resources available for sync in the external system.
	// parentID enables lazy loading: "" lists the top level, a resource ExternalID lists its children.
	ListAvailableResources(ctx context.Context, dsID string, parentID string) ([]types.Resource, error)

	// ListAvailableResourcesPage requests one page on connectors that support cursor pagination.
	ListAvailableResourcesPage(
		ctx context.Context, dsID, parentID, cursor string, pageSize int,
	) ([]types.Resource, string, error)

	// ResolveResourceAncestors returns the deduplicated ExternalIDs of every
	// ancestor that must be expanded to reveal the given (possibly deeply nested)
	// resources in a lazily-loaded picker. Used to restore an existing selection
	// when editing a data source.
	ResolveResourceAncestors(ctx context.Context, dsID string, resourceIDs []string) ([]string, error)

	// ResolveResources resolves user-supplied document references (links or
	// raw tokens) into selectable resources for connectors that support
	// link-based entry. Returns datasource.ErrResourceResolutionUnsupported
	// when the connector does not.
	ResolveResources(ctx context.Context, dsID string, refs []string) ([]types.ResolvedResource, error)

	// ManualSync triggers an immediate sync for a data source
	ManualSync(ctx context.Context, dsID string) (*types.SyncLog, error)

	// PauseDataSource pauses a data source's scheduled syncs
	PauseDataSource(ctx context.Context, id string) error

	// ResumeDataSource resumes a paused data source
	ResumeDataSource(ctx context.Context, id string) error

	// GetSyncLogs retrieves sync history for a data source
	GetSyncLogs(ctx context.Context, dsID string, limit int, offset int) ([]*types.SyncLog, error)

	// GetSyncLog retrieves a specific sync log entry
	GetSyncLog(ctx context.Context, syncLogID string) (*types.SyncLog, error)

	// ProcessSync handles the actual sync operation (called by asynq task)
	ProcessSync(ctx context.Context, task *asynq.Task) error
}

// DataSourceRepository defines database access patterns for data sources
type DataSourceRepository interface {
	// Create inserts a new data source record
	Create(ctx context.Context, ds *types.DataSource) error

	// FindByID retrieves a data source by ID
	FindByID(ctx context.Context, id string) (*types.DataSource, error)

	// FindByKnowledgeBase lists all data sources for a knowledge base
	FindByKnowledgeBase(ctx context.Context, kbID string) ([]*types.DataSource, error)

	// FindByTenantAndType lists all data sources of a connector type in a workspace.
	FindByTenantAndType(ctx context.Context, tenantID uint64, connectorType string) ([]*types.DataSource, error)

	// Update updates an existing data source
	Update(ctx context.Context, ds *types.DataSource) error

	// UpdateStatus changes only the lifecycle status, leaving sync progress
	// written by an in-flight worker intact.
	UpdateStatus(ctx context.Context, id, status string) error

	// PatchSyncSettings updates named settings, checking the original config when replacing resource selection.
	PatchSyncSettings(ctx context.Context, ds *types.DataSource, expectedConfig types.JSON, fields []string) error

	// UpdateSyncState updates only fields produced by a sync run.
	UpdateSyncState(ctx context.Context, ds *types.DataSource) error

	// Delete performs a soft delete
	Delete(ctx context.Context, id string) error

	// FindActive retrieves all active data sources (used for scheduling)
	FindActive(ctx context.Context) ([]*types.DataSource, error)
}

// SyncLogRepository defines database access patterns for sync logs
type SyncLogRepository interface {
	// Create inserts a new sync log entry
	Create(ctx context.Context, log *types.SyncLog) error

	// FindByID retrieves a sync log by ID
	FindByID(ctx context.Context, id string) (*types.SyncLog, error)

	// FindByDataSource lists sync logs for a data source with pagination
	FindByDataSource(ctx context.Context, dsID string, limit int, offset int) ([]*types.SyncLog, error)

	// FindLatest retrieves the most recent sync log for a data source
	FindLatest(ctx context.Context, dsID string) (*types.SyncLog, error)

	// HasRunningSync checks if a data source has any sync currently in "running" status.
	// Used to prevent overlapping sync executions.
	HasRunningSync(ctx context.Context, dsID string) (bool, error)

	// Update updates an existing sync log entry
	Update(ctx context.Context, log *types.SyncLog) error

	// TouchRunningSync records worker acceptance before the first connector call.
	TouchRunningSync(ctx context.Context, log *types.SyncLog) (bool, error)

	// FinishUnqueuedSync settles an untouched log and, for a manual sync,
	// records the error only if the source still matches the submitted snapshot.
	FinishUnqueuedSync(ctx context.Context, log *types.SyncLog, source *types.DataSource) error

	// UpdateResult updates only fields produced by a sync run.
	UpdateResult(ctx context.Context, log *types.SyncLog) error

	// CancelPendingByDataSource marks all non-terminal sync logs for a data source as canceled.
	CancelPendingByDataSource(ctx context.Context, dsID string) error

	// CleanupOldLogs deletes expired terminal logs using each source's policy.
	// Failed logs of live sources are retained because they may be awaiting retry.
	// defaultRetentionDays applies to missing sources and unset policies.
	CleanupOldLogs(ctx context.Context, defaultRetentionDays int) error
}
