package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

// DataSourceStagingRecoveryService accepts one source-owned first import retry.
type DataSourceStagingRecoveryService interface {
	StagingRecoveryPlan(context.Context, string, string) (*types.FeishuStagingRecoveryPlan, error)
	RequestStagingRecovery(
		context.Context,
		string,
		string,
		string,
		*types.KnowledgeProcessOverrides,
	) (*types.FeishuDocumentReparseStatus, error)
	StagingRecoveryStatus(context.Context, string, string) (*types.FeishuDocumentReparseStatus, error)
}

// ScheduledSyncCandidateRepository pages only live, automatically enabled
// sources. Rows contain scheduling metadata, never connector credentials.
type ScheduledSyncCandidateRepository interface {
	ScheduledSyncCandidates(context.Context, string, int) ([]*types.DataSource, error)
}

// DataSourceDocumentReparseService submits exact-document requests through controlled source publication.
type DataSourceDocumentReparseService interface {
	RequestDocumentReparse(context.Context, string, string, *types.KnowledgeProcessOverrides) (
		*types.FeishuDocumentReparseStatus, error)
	DocumentReparseStatus(context.Context, string, string) (*types.FeishuDocumentReparseStatus, error)
}

// DataSourceDocumentDeferralService authorizes and audits exact-document policy changes.
type DataSourceDocumentDeferralService interface {
	ReplaceDocumentDeferrals(context.Context, string, string, []types.SyncDocumentDeferral) (*types.DataSource, error)
}

// DataSourceDocumentDeferralRepository fences policy replacement against running syncs.
type DataSourceDocumentDeferralRepository interface {
	ReplaceDocumentDeferrals(context.Context, *types.DataSource, string, []types.SyncDocumentDeferral) error
}

// DataSourceService defines the interface for data source management operations
type DataSourceService interface {
	// CreateDataSource creates a new data source configuration
	CreateDataSource(ctx context.Context, ds *types.DataSource) (*types.DataSource, error)

	// GetDataSource retrieves a data source by ID
	GetDataSource(ctx context.Context, id string) (*types.DataSource, error)

	// ListDataSources lists all data sources for a knowledge base
	ListDataSources(ctx context.Context, kbID string) ([]*types.DataSource, error)

	// UpdateDataSource updates an existing data source
	UpdateDataSource(ctx context.Context, ds *types.DataSource) (*types.DataSource, error)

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
	ListAvailableResourcePage(
		ctx context.Context,
		dsID string,
		options types.ResourceListOptions,
	) (*types.ResourcePage, error)

	// ResolveResourceAncestors returns the deduplicated ExternalIDs of every
	// ancestor that must be expanded to reveal the given (possibly deeply nested)
	// resources in a lazily-loaded picker. Used to restore an existing selection
	// when editing a data source.
	ResolveResourceAncestors(ctx context.Context, dsID string, resourceIDs []string) ([]string, error)

	// ResolveResourceTargets resolves explicitly named resources (a pasted wiki
	// link/token, or saved resource IDs) for a source bound to tenant-wide
	// platform credentials. Only the named targets are read; nothing is enumerated.
	ResolveResourceTargets(
		ctx context.Context, dsID string, req types.ResourceTargetRequest,
	) (*types.ResourceTargetResolution, error)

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

// DataSourceCredentialModeService switches a Feishu data source atomically between
// platform-managed ("system") and custom ("custom") credential modes after validating
// the target credentials.
type DataSourceCredentialModeService interface {
	SwitchDataSourceCredentialMode(
		ctx context.Context, id string, mode string, credentials map[string]interface{},
	) (*types.DataSource, error)
}

// DataSourceRepository defines database access patterns for data sources
type DataSourceRepository interface {
	// Create inserts a new data source record
	Create(ctx context.Context, ds *types.DataSource) error

	// FindByID retrieves a data source by ID
	FindByID(ctx context.Context, id string) (*types.DataSource, error)

	// FindByKnowledgeBase lists all data sources for a knowledge base
	FindByKnowledgeBase(ctx context.Context, kbID string) ([]*types.DataSource, error)

	// Update updates an existing data source
	Update(ctx context.Context, ds *types.DataSource) error

	// UpdateSyncState updates only fields produced by a sync run.
	UpdateSyncState(ctx context.Context, ds *types.DataSource) error

	// UpdateStatus changes only administrator-owned status and updated_at.
	UpdateStatus(ctx context.Context, id string, status string) error

	// Delete performs a soft delete
	Delete(ctx context.Context, id string) error

	// FindActive retrieves scheduled active/error sources, excluding paused
	// and revoked sources. The method name is retained for compatibility.
	FindActive(ctx context.Context) ([]*types.DataSource, error)
}

// SyncLogRepository defines database access patterns for sync logs
// SyncExecutionRepository is the atomic execution protocol. All execution
// metadata writes must use WriteExecution, never the unfenced CRUD methods.
type SyncExecutionRepository interface {
	ClaimExecution(ctx context.Context, dsID, logID string, tenantID uint64) (types.SyncExecution, bool, error)
	WriteExecution(
		ctx context.Context, execution types.SyncExecution, ds *types.DataSource, log *types.SyncLog, release bool,
	) (bool, error)
	HeartbeatExecution(ctx context.Context, execution types.SyncExecution) (bool, error)
}

type SyncLogRepository interface {
	// Create inserts a new sync log entry
	Create(ctx context.Context, log *types.SyncLog) error

	// CreateIfNoRunning atomically admits one queued/running sync per datasource.
	// This is an admission guard, not an execution lease for task redelivery.
	CreateIfNoRunning(ctx context.Context, log *types.SyncLog) (bool, error)

	// FindByID retrieves a sync log by ID
	FindByID(ctx context.Context, id string) (*types.SyncLog, error)

	// FindByDataSource lists sync logs for a data source with pagination
	FindByDataSource(ctx context.Context, dsID string, limit int, offset int) ([]*types.SyncLog, error)

	// FindLatest retrieves the most recent sync log for a data source
	FindLatest(ctx context.Context, dsID string) (*types.SyncLog, error)

	// HasRunningSync checks if a data source has any sync currently in "running" status.
	// Diagnostic only: admission must use CreateIfNoRunning, not check-then-create.
	HasRunningSync(ctx context.Context, dsID string) (bool, error)

	// Update updates an existing sync log entry
	Update(ctx context.Context, log *types.SyncLog) error

	// UpdateResult updates only fields produced by a sync run.
	UpdateResult(ctx context.Context, log *types.SyncLog) error

	// CancelPendingByDataSource marks all non-terminal sync logs for a data source as canceled.
	CancelPendingByDataSource(ctx context.Context, dsID string) error

	// CleanupOldLogs deletes sync logs older than the retention period
	CleanupOldLogs(ctx context.Context, retentionDays int) error
}
