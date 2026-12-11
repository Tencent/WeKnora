package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/textproto"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/datasource"
	feishuCore "github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/feishusafety"
	"github.com/Tencent/WeKnora/internal/feishusynccontrol"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/officeguard"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/hibiken/asynq"
)

// DataSourceService implements the DataSourceService interface
type DataSourceService struct {
	feishuIdentity    *FeishuPersonalService
	dsRepo            interfaces.DataSourceRepository
	syncLogRepo       interfaces.SyncLogRepository
	knowledgeService  interfaces.KnowledgeService
	kbService         interfaces.KnowledgeBaseService
	taskEnqueuer      interfaces.TaskEnqueuer
	connectorRegistry *datasource.ConnectorRegistry
	scheduler         *datasource.Scheduler
	tenantRepo        interfaces.TenantRepository
	tagService        interfaces.KnowledgeTagService
	audit             interfaces.AuditLogService
}

// NewDataSourceService creates a new data source service
func NewDataSourceService(
	dsRepo interfaces.DataSourceRepository,
	syncLogRepo interfaces.SyncLogRepository,
	knowledgeService interfaces.KnowledgeService,
	kbService interfaces.KnowledgeBaseService,
	taskEnqueuer interfaces.TaskEnqueuer,
	connectorRegistry *datasource.ConnectorRegistry,
	scheduler *datasource.Scheduler,
	tenantRepo interfaces.TenantRepository,
	tagService interfaces.KnowledgeTagService,
	audit interfaces.AuditLogService,
) interfaces.DataSourceService {
	return &DataSourceService{
		dsRepo:            dsRepo,
		syncLogRepo:       syncLogRepo,
		knowledgeService:  knowledgeService,
		kbService:         kbService,
		taskEnqueuer:      taskEnqueuer,
		connectorRegistry: connectorRegistry,
		scheduler:         scheduler,
		tenantRepo:        tenantRepo,
		tagService:        tagService,
		audit:             audit,
	}
}

// CreateDataSource creates a new data source configuration
func (s *DataSourceService) CreateDataSource(
	ctx context.Context,
	ds *types.DataSource,
) (*types.DataSource, error) {
	if ds == nil {
		return nil, datasource.ErrDataSourceInvalid
	}
	if datasource.LegacyFeishuSyncSuspended(ds.Type) {
		return nil, datasource.ErrLegacyFeishuSyncSuspended
	}
	if err := datasource.ValidateSyncSchedule(ds.SyncSchedule); err != nil {
		return nil, err
	}

	// Source configuration needs KB metadata, not protected document content.
	// Another source's hold must not prevent adding a healthy source here.
	kb, err := s.kbService.GetKnowledgeBaseByID(
		types.WithLegacyKBAdminMetadata(ctx, ds.KnowledgeBaseID), ds.KnowledgeBaseID)
	if err != nil || kb == nil {
		return nil, datasource.ErrKnowledgeBaseNotFound
	}
	if kb.TenantID != ds.TenantID {
		return nil, datasource.ErrKnowledgeBaseNotFound
	}

	// Validate connector type
	_, err = s.connectorRegistry.Get(ds.Type)
	if err != nil {
		return nil, err
	}

	// Validate configuration
	cfg, err := ds.ParseConfig()
	if err != nil {
		return nil, datasource.ErrInvalidConfig
	}
	if cfg != nil {
		if err := cfg.ValidateFeishuCredentialMode(ds.Type); err != nil {
			return nil, err
		}
		cfg.StripNonSecretCredentials(ds.Type)
		if blob, err := cfg.ToJSON(); err == nil {
			ds.Config = blob
		}
	}
	if err := s.validateDataSourceConfig(ctx, ds); err != nil {
		return nil, err
	}

	// Create in database
	if err := s.dsRepo.Create(ctx, ds); err != nil {
		logger.Errorf(ctx, "failed to create data source: %v", err)
		return nil, err
	}

	// Register cron schedule if configured
	if ds.SyncSchedule != "" && ds.Status == types.DataSourceStatusActive {
		if err := s.scheduler.AddOrUpdate(ds); err != nil {
			logger.Warnf(ctx, "failed to register cron for ds=%s: %v", ds.ID, err)
		}
	}

	logger.Infof(ctx, "data source created: id=%s type=%s kb=%s", ds.ID, ds.Type, ds.KnowledgeBaseID)
	recordKBActivity(ctx, s.audit, ds.TenantID, ds.KnowledgeBaseID, types.AuditActionDataSourceCreated,
		"data_source", ds.ID, types.AuditOutcomeSuccess,
		map[string]any{"name": ds.Name, "type": ds.Type})
	return ds, nil
}

// GetDataSource retrieves a data source by ID
func (s *DataSourceService) GetDataSource(ctx context.Context, id string) (*types.DataSource, error) {
	ds, err := s.dsRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	ds.SyncHealth = ds.DescribeSyncHealth()
	return ds, nil
}

// ListDataSources lists all data sources for a knowledge base
func (s *DataSourceService) ListDataSources(ctx context.Context, kbID string) ([]*types.DataSource, error) {
	dataSources, err := s.dsRepo.FindByKnowledgeBase(ctx, kbID)
	if err != nil {
		logger.Errorf(ctx, "failed to list data sources: %v", err)
		return nil, err
	}

	// Attach latest sync log to each data source
	for _, ds := range dataSources {
		log, _ := s.syncLogRepo.FindLatest(ctx, ds.ID)
		if log != nil {
			ds.LatestSyncLog = log
		}
		ds.SyncHealth = ds.DescribeSyncHealth()
	}

	return dataSources, nil
}

// UpdateDataSource updates an existing data source
func (s *DataSourceService) UpdateDataSource(
	ctx context.Context,
	ds *types.DataSource,
) (*types.DataSource, error) {
	if ds == nil || ds.ID == "" {
		return nil, datasource.ErrDataSourceInvalid
	}

	// Verify data source exists
	existing, err := s.dsRepo.FindByID(ctx, ds.ID)
	if err != nil {
		return nil, err
	}
	if datasource.LegacyFeishuSyncSuspended(existing.Type) ||
		datasource.LegacyFeishuSyncSuspended(ds.Type) {
		return nil, datasource.ErrLegacyFeishuSyncSuspended
	}

	if ds.KnowledgeBaseID == "" {
		ds.KnowledgeBaseID = existing.KnowledgeBaseID
	}
	if ds.KnowledgeBaseID != existing.KnowledgeBaseID {
		return nil, fmt.Errorf("changing knowledge base is not allowed")
	}

	if e := checkFeishuSourceOwner(ctx, existing); e != nil {
		return nil, e
	}
	if ds.TenantID == 0 {
		ds.TenantID = existing.TenantID
	}
	if ds.TenantID != existing.TenantID {
		return nil, datasource.ErrDataSourceInvalid
	}
	if ds.Type == "" {
		ds.Type = existing.Type
	}
	if len(ds.Config) == 0 && ds.Type != existing.Type {
		// A type change needs its explicit matching configuration and normal
		// validation; an omitted config must not reuse a different connector's.
		return nil, datasource.ErrDataSourceInvalid
	}
	if err := datasource.ValidateSyncSchedule(ds.SyncSchedule); err != nil {
		return nil, err
	}

	// Credentials NEVER flow through this endpoint — they live behind the
	// /credentials subresource. Force-preserve the stored credentials map
	// regardless of what the body says. Log a warning if a stale caller
	// passes one so we can spot them and migrate later. Non-credential
	// fields of Config (Type / ResourceIDs / Settings) flow through.
	var mergedCfg, existingParsedCfg *types.DataSourceConfig
	if len(ds.Config) > 0 {
		incomingCfg, parseIncErr := ds.ParseConfig()
		if parseIncErr != nil {
			return nil, datasource.ErrInvalidConfig
		}
		existingCfg, parseExErr := existing.ParseConfig()
		if parseExErr != nil {
			return nil, parseExErr
		}
		if incomingCfg != nil {
			if err := incomingCfg.ValidateFeishuCredentialMode(ds.Type); err != nil {
				return nil, err
			}
			if types.IsFeishuSystemConnectorType(existing.Type) ||
				types.IsFeishuSystemConnectorType(ds.Type) {
				existingIsSystem := existingCfg != nil && existingCfg.UsesSystemFeishu(existing.Type)
				incomingIsSystem := incomingCfg.UsesSystemFeishu(ds.Type)
				if existingIsSystem != incomingIsSystem {
					return nil, fmt.Errorf(
						"changing Feishu credential mode requires the credential-mode endpoint",
					)
				}
				if existingIsSystem && hasNonSystemCredentialKeys(incomingCfg.Credentials) {
					return nil, fmt.Errorf(
						"system-managed Feishu credentials cannot be modified through update",
					)
				}
			}
			if incomingCfg.HasCredentials() {
				logger.Warnf(ctx,
					"deprecated: credentials in PUT /datasource/%s body are ignored; use "+
						"PUT /credentials instead",
					secutils.SanitizeForLog(ds.ID))
			}
			merged := *incomingCfg
			if existingCfg != nil {
				merged.Credentials = existingCfg.Credentials
			} else {
				merged.Credentials = nil
			}
			merged.StripNonSecretCredentials(ds.Type)
			if blob, err := merged.ToJSON(); err == nil {
				ds.Config = blob
			}
			mergedCfg = &merged
			existingParsedCfg = existingCfg
		}
	}

	// Validate new configuration if non-credential fields changed. Skip
	// when there are no stored credentials yet (validators would fail with
	// no token to call the live API) and when the parsed config is
	// structurally identical.
	configActuallyChanged := true
	if mergedCfg != nil && existingParsedCfg != nil {
		configActuallyChanged = !reflect.DeepEqual(*mergedCfg, *existingParsedCfg)
	}
	if len(ds.Config) == 0 || !configActuallyChanged {
		// AES-GCM serialization generates a fresh nonce even for unchanged
		// credentials. Preserve stored bytes for cron/name-only updates so the
		// repository's configuration fence does not mistake re-encryption for
		// a source identity/permission change. Genuine config edits still fence.
		ds.Config = existing.Config
	}
	oldConfig, oldParseErr := existing.ParseConfig()
	if oldParseErr != nil {
		return nil, oldParseErr
	}
	oldRef, refErr := types.ParseFeishuSourceReference(oldConfig)
	if refErr != nil {
		return nil, refErr
	}
	newConfig, newParseErr := ds.ParseConfig()
	if newParseErr != nil {
		return nil, newParseErr
	}
	if _, err := newConfig.FeishuDocumentParserOverrides(); err != nil {
		return nil, err
	}
	newRef, refErr := types.ParseFeishuSourceReference(newConfig)
	if refErr != nil {
		return nil, refErr
	}
	if oldRef != nil &&
		(newRef == nil ||
			newRef.OwnerUserID != oldRef.OwnerUserID ||
			newRef.Kind != oldRef.Kind ||
			newRef.AppID != oldRef.AppID) {
		return nil, types.ErrFeishuIdentityReference
	}
	if newRef != nil && configActuallyChanged {
		if e := s.validateDataSourceConfig(ctx, ds); e != nil {
			return nil, e
		}
	}
	hasCreds := mergedCfg != nil && mergedCfg.HasConfiguredCredentials(ds.Type)
	if hasCreds && (ds.Type != existing.Type || configActuallyChanged) {
		if err := s.validateDataSourceConfig(ctx, ds); err != nil {
			return nil, err
		}
	}

	updateCtx := ctx
	if ds.Type == existing.Type && ds.KnowledgeBaseID == existing.KnowledgeBaseID &&
		reflect.DeepEqual(ds.Config, existing.Config) {
		updateCtx = apprepo.WithPreservedSourceConfiguration(ctx)
	}
	if err := s.dsRepo.Update(updateCtx, ds); err != nil {
		logger.Errorf(ctx, "failed to update data source: %v", err)
		return nil, err
	}

	// Update cron schedule
	if err := s.scheduler.AddOrUpdate(ds); err != nil {
		logger.Warnf(ctx, "failed to update cron for ds=%s: %v", ds.ID, err)
	}

	logger.Infof(ctx, "data source updated: id=%s", ds.ID)
	recordKBActivity(ctx, s.audit, ds.TenantID, ds.KnowledgeBaseID, types.AuditActionDataSourceUpdated,
		"data_source", ds.ID, types.AuditOutcomeSuccess,
		map[string]any{"name": ds.Name, "type": ds.Type, "changed_fields": []string{"settings"}})
	return ds, nil
}

func hasNonSystemCredentialKeys(creds map[string]interface{}) bool {
	for k := range creds {
		if k != "credential_source" {
			return true
		}
	}
	return false
}

// UpdateDataSourceCredentials replaces the connector credential map. This is
// a single atomic write; the previous credential set is discarded entirely
// (callers cannot patch individual keys because half-configured connector
// auth is meaningless). After persisting, the live connection is validated
// so the caller learns immediately if the new credentials are wrong.
func (s *DataSourceService) UpdateDataSourceCredentials(
	ctx context.Context, id string, credentials map[string]interface{},
) (*types.DataSource, error) {
	if id == "" {
		return nil, datasource.ErrDataSourceInvalid
	}
	existing, err := s.dsRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	parsed, err := existing.ParseConfig()
	if err != nil {
		return nil, err
	}
	if parsed == nil {
		parsed = &types.DataSourceConfig{Type: existing.Type}
	}
	if (existing.Type == types.ConnectorTypeConfluence && parsed.UsesSystemConfluence()) ||
		parsed.UsesSystemFeishu(existing.Type) {
		return nil, fmt.Errorf("system-managed credentials cannot be modified")
	}
	if types.IsFeishuSystemConnectorType(existing.Type) {
		tmp := types.DataSourceConfig{Type: existing.Type, Credentials: credentials}
		if tmp.HasSystemCredentialMarker() {
			return nil, fmt.Errorf("switching to system Feishu mode requires the credential-mode endpoint")
		}
	}
	parsed.Credentials = credentials
	parsed.StripNonSecretCredentials(existing.Type)
	blob, err := parsed.ToJSON()
	if err != nil {
		return nil, err
	}
	existing.Config = blob

	// Run live validation now that the credentials are in place — surfaces
	// "wrong token" feedback immediately to the user instead of waiting for
	// the next scheduled sync.
	if err := s.validateDataSourceConfig(ctx, existing); err != nil {
		return nil, err
	}
	if err := s.dsRepo.Update(ctx, existing); err != nil {
		return nil, err
	}
	logger.Infof(ctx, "DataSource credentials updated: id=%s", secutils.SanitizeForLog(id))
	recordKBActivity(
		ctx,
		s.audit,
		existing.TenantID,
		existing.KnowledgeBaseID,
		types.AuditActionDataSourceUpdated,
		"data_source",
		existing.ID,
		types.AuditOutcomeSuccess,
		map[string]any{
			"name":           existing.Name,
			"type":           existing.Type,
			"changed_fields": []string{"credentials"},
		},
	)
	return existing, nil
}

// ClearDataSourceCredentials wipes the connector credential map without
// touching any other config field. Idempotent.
func (s *DataSourceService) ClearDataSourceCredentials(ctx context.Context, id string) error {
	if id == "" {
		return datasource.ErrDataSourceInvalid
	}
	existing, err := s.dsRepo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	parsed, err := existing.ParseConfig()
	if err != nil {
		return err
	}
	if parsed == nil {
		return nil
	}
	if (existing.Type == types.ConnectorTypeConfluence && parsed.UsesSystemConfluence()) ||
		parsed.UsesSystemFeishu(existing.Type) {
		return fmt.Errorf("system-managed credentials cannot be removed")
	}
	parsed.StripNonSecretCredentials(existing.Type)
	if !parsed.HasConfiguredCredentials(existing.Type) {
		blob, err := parsed.ToJSON()
		if err != nil {
			return err
		}
		existing.Config = blob
		return s.dsRepo.Update(ctx, existing)
	}
	parsed.Credentials = nil
	blob, err := parsed.ToJSON()
	if err != nil {
		return err
	}
	existing.Config = blob
	if err := s.dsRepo.Update(ctx, existing); err != nil {
		return err
	}
	logger.Infof(ctx, "DataSource credentials cleared by user: id=%s", secutils.SanitizeForLog(id))
	recordKBActivity(
		ctx,
		s.audit,
		existing.TenantID,
		existing.KnowledgeBaseID,
		types.AuditActionDataSourceUpdated,
		"data_source",
		existing.ID,
		types.AuditOutcomeSuccess,
		map[string]any{
			"name":           existing.Name,
			"type":           existing.Type,
			"changed_fields": []string{"credentials"},
		},
	)
	return nil
}

// SwitchDataSourceCredentialMode atomically switches a mainland Feishu data source
// between platform-managed ("system") and custom ("custom") credential modes.
//
// Target credentials are validated live before any persistence occurs: if validation
// fails, the existing data source row and its credentials remain completely untouched.
// Successful transitions persist the mode change, clear old credentials, and store
// new encrypted credentials (if custom) in one atomic repository update.
func (s *DataSourceService) SwitchDataSourceCredentialMode(
	ctx context.Context,
	id string,
	mode string,
	credentials map[string]interface{},
) (*types.DataSource, error) {
	if id == "" {
		return nil, datasource.ErrDataSourceInvalid
	}
	mode = strings.TrimSpace(mode)
	if mode != types.CredentialSourceSystem && mode != "custom" {
		return nil, fmt.Errorf("unsupported credential mode %q", mode)
	}
	existing, err := s.dsRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if datasource.LegacyFeishuSyncSuspended(existing.Type) {
		return nil, datasource.ErrLegacyFeishuSyncSuspended
	}
	if !types.IsFeishuSystemConnectorType(existing.Type) {
		return nil, fmt.Errorf("%s does not support Feishu credential mode switching", existing.Type)
	}
	if e := checkFeishuSourceOwner(ctx, existing); e != nil {
		return nil, e
	}
	existingCfg, err := existing.ParseConfig()
	if err != nil {
		return nil, err
	}
	if existingCfg == nil {
		existingCfg = &types.DataSourceConfig{Type: existing.Type}
	}
	if ref, err := types.ParseFeishuSourceReference(existingCfg); err != nil {
		return nil, err
	} else if ref != nil {
		return nil, types.ErrFeishuIdentityReference
	}

	nextSettings := make(map[string]interface{}, len(existingCfg.Settings)+1)
	for k, v := range existingCfg.Settings {
		nextSettings[k] = v
	}
	for _, key := range []string{"app_id", "app_secret", "base_url", "credential_source"} {
		delete(nextSettings, key)
	}
	nextCfg := types.DataSourceConfig{
		Type:        existing.Type,
		ResourceIDs: slices.Clone(existingCfg.ResourceIDs),
		Settings:    nextSettings,
	}

	switch mode {
	case types.CredentialSourceSystem:
		for k, v := range credentials {
			if k == "credential_source" {
				if s, ok := v.(string); ok && (s == "" || s == types.CredentialSourceSystem) {
					continue
				}
			}
			return nil, fmt.Errorf("system Feishu mode does not accept custom credentials")
		}
		nextCfg.Settings["credential_source"] = types.CredentialSourceSystem
		nextCfg.Credentials = nil
	case "custom":
		if len(credentials) == 0 {
			return nil, fmt.Errorf("custom credentials are required")
		}
		cleanCreds := make(map[string]interface{}, len(credentials))
		for k, v := range credentials {
			if k == "credential_source" {
				if s, ok := v.(string); ok && s != "" {
					return nil, fmt.Errorf("custom Feishu mode cannot specify credential_source=%s", s)
				}
				continue
			}
			cleanCreds[k] = v
		}
		if len(cleanCreds) == 0 {
			return nil, fmt.Errorf("custom credentials are required")
		}
		nextCfg.Credentials = cleanCreds
	}

	if err := nextCfg.ValidateFeishuCredentialMode(existing.Type); err != nil {
		return nil, err
	}
	nextCfg.StripNonSecretCredentials(existing.Type)
	blob, err := nextCfg.ToJSON()
	if err != nil {
		return nil, err
	}

	candidate := *existing
	candidate.Config = blob
	if err := s.validateDataSourceConfig(ctx, &candidate); err != nil {
		return nil, err
	}
	if err := s.dsRepo.Update(ctx, &candidate); err != nil {
		return nil, err
	}
	logger.Infof(ctx, "DataSource credential mode switched atomically: id=%s mode=%s",
		secutils.SanitizeForLog(id), mode)
	recordKBActivity(
		ctx,
		s.audit,
		existing.TenantID,
		existing.KnowledgeBaseID,
		types.AuditActionDataSourceUpdated,
		"data_source",
		existing.ID,
		types.AuditOutcomeSuccess,
		map[string]any{
			"name":            existing.Name,
			"type":            existing.Type,
			"credential_mode": mode,
			"changed_fields":  []string{"credential_mode", "credentials"},
		},
	)
	return &candidate, nil
}

// DeleteDataSource deletes a data source (soft delete)
func (s *DataSourceService) DeleteDataSource(ctx context.Context, id string) error {
	// Verify data source exists
	existing, err := s.dsRepo.FindByID(ctx, id)
	if err != nil {
		return err
	}

	if err := s.dsRepo.Delete(ctx, id); err != nil {
		logger.Errorf(ctx, "failed to delete data source: %v", err)
		return err
	}

	// Remove cron schedule
	s.scheduler.Remove(id)

	// Cancel any pending/running sync logs so queued asynq tasks won't retry
	if err := s.syncLogRepo.CancelPendingByDataSource(ctx, id); err != nil {
		logger.Warnf(ctx, "failed to cancel pending sync logs for ds=%s: %v", id, err)
	}

	logger.Infof(ctx, "data source deleted: id=%s", id)
	recordKBActivity(
		ctx,
		s.audit,
		existing.TenantID,
		existing.KnowledgeBaseID,
		types.AuditActionDataSourceDeleted,
		"data_source",
		existing.ID,
		types.AuditOutcomeSuccess,
		map[string]any{"name": existing.Name, "type": existing.Type},
	)
	return nil
}

// ValidateConnection tests the connection to an external data source
func (s *DataSourceService) ValidateConnection(ctx context.Context, dsID string) error {
	ds, err := s.GetDataSource(ctx, dsID)
	if err != nil {
		return err
	}

	// Get connector
	connector, err := s.connectorRegistry.Get(ds.Type)
	if err != nil {
		return err
	}

	// Parse configuration
	config, err := ds.ParseConfig()
	if err != nil {
		return datasource.ErrInvalidConfig
	}

	ctx, err = s.bindFeishuSource(ctx, ds)
	if err != nil {
		return err
	}
	// Validate connection
	if err := connector.Validate(ctx, config); err != nil {
		// Update data source with error
		ds.Status = types.DataSourceStatusError
		ds.ErrorMessage = err.Error()
		_ = s.dsRepo.Update(ctx, ds)
		return err
	}

	// Clear error if it was previously in error state
	if ds.Status == types.DataSourceStatusError {
		ds.Status = types.DataSourceStatusActive
		ds.ErrorMessage = ""
		_ = s.dsRepo.Update(ctx, ds)
	}

	return nil
}

// ListAvailableResources lists resources available for sync in the external system.
// parentID enables lazy (on-demand) loading of hierarchical resources: pass "" to
// list the top level, or a resource's ExternalID to list only its direct children.
func (s *DataSourceService) ListAvailableResources(
	ctx context.Context, dsID, parentID string,
) ([]types.Resource, error) {
	ds, err := s.GetDataSource(ctx, dsID)
	if err != nil {
		return nil, err
	}

	// Get connector
	connector, err := s.connectorRegistry.Get(ds.Type)
	if err != nil {
		return nil, err
	}

	// Parse configuration
	config, err := ds.ParseConfig()
	if err != nil {
		return nil, datasource.ErrInvalidConfig
	}

	ctx, err = s.bindFeishuSource(ctx, ds)
	if err != nil {
		return nil, err
	}
	// List resources
	resources, err := connector.ListResources(ctx, config, parentID)
	if err != nil {
		logger.Errorf(ctx, "failed to list resources: %v", err)
		return nil, err
	}

	return resources, nil
}

// ListAvailableResourcePage lists one bounded page through an optional connector capability.
func (s *DataSourceService) ListAvailableResourcePage(
	ctx context.Context,
	dsID string,
	options types.ResourceListOptions,
) (*types.ResourcePage, error) {
	ds, err := s.GetDataSource(ctx, dsID)
	if err != nil {
		return nil, err
	}
	connector, err := s.connectorRegistry.Get(ds.Type)
	if err != nil {
		return nil, err
	}
	config, err := ds.ParseConfig()
	if err != nil {
		return nil, datasource.ErrInvalidConfig
	}
	if paged, ok := connector.(datasource.PagedResourceConnector); ok {
		return paged.ListResourcePage(ctx, config, options)
	}
	return nil, fmt.Errorf("connector %s does not support paged resource listing", ds.Type)
}

// ResolveResourceAncestors resolves the ancestor ExternalIDs needed to reveal the
// given resources in a lazily-loaded picker (see the connector method for details).
func (s *DataSourceService) ResolveResourceAncestors(
	ctx context.Context, dsID string, resourceIDs []string,
) ([]string, error) {
	if len(resourceIDs) == 0 {
		return []string{}, nil
	}

	ds, err := s.GetDataSource(ctx, dsID)
	if err != nil {
		return nil, err
	}

	connector, err := s.connectorRegistry.Get(ds.Type)
	if err != nil {
		return nil, err
	}

	config, err := ds.ParseConfig()
	if err != nil {
		return nil, datasource.ErrInvalidConfig
	}

	ctx, err = s.bindFeishuSource(ctx, ds)
	if err != nil {
		return nil, err
	}
	ancestors, err := connector.ResolveResourceAncestors(ctx, config, resourceIDs)
	if err != nil {
		logger.Errorf(ctx, "failed to resolve resource ancestors: %v", err)
		return nil, err
	}

	return ancestors, nil
}

// ResolveResourceTargets resolves explicitly named resources for a source bound
// to tenant-wide platform credentials. Only the connector that offers the
// capability may serve it; other connectors must not silently downgrade to a
// full listing, so the absence of the capability is an error.
func (s *DataSourceService) ResolveResourceTargets(
	ctx context.Context, dsID string, req types.ResourceTargetRequest,
) (*types.ResourceTargetResolution, error) {
	ds, err := s.GetDataSource(ctx, dsID)
	if err != nil {
		return nil, err
	}

	connector, err := s.connectorRegistry.Get(ds.Type)
	if err != nil {
		return nil, err
	}
	resolver, ok := connector.(datasource.ResourceTargetResolver)
	if !ok {
		return nil, datasource.ErrResourceTargetModeUnsupported
	}

	config, err := ds.ParseConfig()
	if err != nil {
		return nil, datasource.ErrInvalidConfig
	}

	ctx, err = s.bindFeishuSource(ctx, ds)
	if err != nil {
		return nil, err
	}
	resolution, err := resolver.ResolveResourceTargets(ctx, config, req)
	if err != nil {
		logger.Errorf(ctx, "failed to resolve resource targets: %v", err)
		return nil, err
	}
	if resolution == nil {
		resolution = &types.ResourceTargetResolution{}
	}
	if resolution.Resources == nil {
		resolution.Resources = []types.Resource{}
	}
	return resolution, nil
}

// ManualSync triggers an immediate sync for a data source
func (s *DataSourceService) ManualSync(ctx context.Context, dsID string) (*types.SyncLog, error) {
	return s.manualSyncUsing(
		ctx,
		dsID,
		func(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
			if s.taskEnqueuer == nil {
				return nil, errors.New("sync queue unavailable")
			}
			return s.taskEnqueuer.Enqueue(task, opts...)
		},
	)
}

func (s *DataSourceService) manualSyncUsing(
	ctx context.Context,
	dsID string,
	enqueue func(*asynq.Task, ...asynq.Option) (*asynq.TaskInfo, error),
) (*types.SyncLog, error) {
	ds, err := s.GetDataSource(ctx, dsID)
	if err != nil {
		return nil, err
	}
	if feishusynccontrol.ReconciliationPolicy(ctx, ds.ID) != "" {
		manager := feishusynccontrol.Recovery()
		if manager == nil {
			return nil, feishusynccontrol.ErrRecoveryRejected
		}
		if _, _, err := manager.ReconciliationAuthorization(ctx, ds.ID); err != nil {
			return nil, err
		}
	} else if e := checkFeishuSourceOwner(ctx, ds); e != nil {
		return nil, &datasource.SyncAdmissionError{Reason: "sync_source_permission_denied", Cause: e}
	}
	if datasource.LegacyFeishuSyncSuspended(ds.Type) {
		return nil, datasource.ErrLegacyFeishuSyncSuspended
	}
	if !datasource.LegacyFeishuSourceAllowed(ds.Type, ds.ID) {
		return nil, datasource.ErrLegacyFeishuSourceNotAllowed
	}
	if err := feishuSourceAdmissionState(ctx, ds); err != nil {
		return nil, err
	}
	approvedDelivery := false
	normalQueued := false
	admissionFingerprint := ""
	if feishusafety.Scoped(feishusafety.LegacyContext(ctx, ds.Type, ds.ID)) {
		fingerprint, fpErr := feishusafety.SourceConfigFingerprint(
			ds.ID,
			ds.KnowledgeBaseID,
			ds.Type,
			ds.LegacyAccessState,
			ds.TenantID,
			ds.Config,
		)
		if fpErr != nil {
			return nil, fpErr
		}
		admissionFingerprint = fingerprint
		if types.ApprovedSyncLaneEnabled() && feishusynccontrol.ReconciliationPolicy(ctx, ds.ID) == "" {
			normalQueued, err = s.queueSourceAdmission(ctx, ds, fingerprint)
			if err != nil {
				if errors.Is(err, feishusynccontrol.ErrNormalQueueStopped) {
					return nil, &datasource.SyncAdmissionError{Reason: "sync_platform_stopped", Cause: err}
				}
				if errors.Is(err, feishusynccontrol.ErrNormalQueueSafetyUnavailable) {
					return nil, &datasource.SyncAdmissionError{Reason: "sync_safety_unavailable", Cause: err}
				}
				if !errors.Is(err, feishusynccontrol.ErrRecoveryRejected) {
					return nil, err
				}
				return nil, &datasource.SyncAdmissionError{Reason: "sync_source_permission_denied", Cause: err}
			}
		}
		ctx = feishusafety.WithRecoveryExecution(ctx, fingerprint, "", 0)
		approvedDelivery = normalQueued
		if !normalQueued {
			ctx, approvedDelivery, err = feishusynccontrol.BindApprovedSource(ctx, ds.ID, fingerprint)
		}
		if err != nil {
			logger.Warnf(ctx, "Feishu sync admission rejected source=%s stage=bind cause=%v", ds.ID, err)
			return nil, &datasource.SyncAdmissionError{
				Reason: feishusynccontrol.AdmissionFailureReason(ctx, ds.ID, fingerprint), Cause: err,
			}
		}

	}
	if err := feishusafety.CheckLegacy(ctx, ds.Type, ds.ID); err != nil && !normalQueued {
		logger.Warnf(ctx, "Feishu sync admission rejected source=%s stage=guard cause=%v", ds.ID, err)
		return nil, &datasource.SyncAdmissionError{
			Reason: feishusynccontrol.AdmissionFailureReason(ctx, ds.ID, admissionFingerprint), Cause: err,
		}
	}

	if ds.Status != types.DataSourceStatusActive &&
		ds.Status != types.DataSourceStatusError &&
		ds.Status != types.DataSourceStatusPaused {
		return nil, datasource.ErrDataSourceNotActive
	}

	// Create sync log
	syncLog := &types.SyncLog{
		DataSourceID: dsID,
		TenantID:     ds.TenantID,
		Status:       types.SyncLogStatusRunning,
		StartedAt:    time.Now().UTC(),
	}

	prepared, err := s.prepareSignedReferenceReconciliation(ctx, ds)
	if err != nil {
		return nil, err
	}
	if prepared != nil {
		syncLog = prepared
	} else {
		created, err := s.syncLogRepo.CreateIfNoRunning(ctx, syncLog)
		if err != nil {
			logger.Errorf(ctx, "failed to create sync log: %v", err)
			return nil, err
		}
		if !created {
			current, readErr := s.syncLogRepo.FindLatest(ctx, dsID)
			if readErr != nil {
				return nil, readErr
			}
			if current != nil && current.Status == types.SyncLogStatusRunning {
				return current, nil
			}
			return nil, datasource.ErrSyncAlreadyRunning
		}
	}

	// Enqueue sync task
	payload := &types.DataSourceSyncPayload{
		DataSourceID: dsID,
		TenantID:     ds.TenantID,
		SyncLogID:    syncLog.ID,
		ForceFull:    false,
		Initiator:    types.TaskInitiatorFromContext(ctx),
		Trigger:      "manual",
	}
	if documentOnly, _ := ctx.Value(documentReparseRunKey{}).(bool); documentOnly {
		payload.Trigger = "document_reparse"
	}
	if policy := feishusynccontrol.ReconciliationPolicy(ctx, ds.ID); policy != "" {
		payload.ReconciliationPolicyID = policy
		payload.ForceFull = true
		payload.Trigger = "source_reconciliation"
	}
	langfuse.InjectTracing(ctx, payload)

	payloadJSON, _ := json.Marshal(payload)
	queueName := types.QueueSync
	if !types.FeishuConnectorType(ds.Type) {
		queueName = types.QueueGeneralSync
	}
	if approvedDelivery {
		queueName = types.QueueApprovedSync
	}
	task := asynq.NewTask(types.TypeDataSourceSync, payloadJSON,
		asynq.Queue(queueName), asynq.MaxRetry(5), asynq.Timeout(dataSourceSyncTimeout(dsID)))

	info, err := enqueue(task)
	if err != nil {
		logger.Errorf(ctx, "failed to enqueue sync task: %v", err)
		repo, repoErr := s.executionRepo()
		if repoErr != nil {
			return nil, repoErr
		}
		owner, claimed, claimErr := repo.ClaimExecution(ctx, ds.ID, syncLog.ID, ds.TenantID)
		if claimErr != nil {
			return nil, claimErr
		}
		if !claimed {
			return nil, err
		}
		syncLog.Status = types.SyncLogStatusFailed
		syncLog.FinishedAt = timePtr(time.Now().UTC())
		syncLog.ErrorMessage = err.Error()
		if ds.Status != types.DataSourceStatusPaused {
			ds.Status = types.DataSourceStatusError
		}
		ds.ErrorMessage = fmt.Sprintf("Failed to enqueue sync: %v", err)
		if writeErr := s.writeSyncExecution(types.WithSyncExecution(ctx, owner), ds, syncLog, true); writeErr != nil {
			return nil, writeErr
		}
		recordKBActivity(
			ctx,
			s.audit,
			ds.TenantID,
			ds.KnowledgeBaseID,
			types.AuditActionDataSourceSyncFailed,
			"data_source",
			ds.ID,
			types.AuditOutcomeFailed,
			map[string]any{
				"name":        ds.Name,
				"type":        ds.Type,
				"sync_log_id": syncLog.ID,
				"trigger":     "manual",
			},
		)
		return nil, err
	}

	logger.Infof(ctx, "sync task enqueued: ds=%s syncLog=%s", dsID, syncLog.ID)
	recordKBActivity(ctx, s.audit, ds.TenantID, ds.KnowledgeBaseID, types.AuditActionDataSourceSyncStarted,
		"data_source", ds.ID, types.AuditOutcomeAccepted,
		map[string]any{
			"name": ds.Name, "type": ds.Type, "sync_log_id": syncLog.ID,
			"task_id": info.ID, "trigger": "manual", "processing_status": "pending",
		})
	return syncLog, nil
}

// PauseDataSource pauses a data source's scheduled syncs
func (s *DataSourceService) PauseDataSource(ctx context.Context, id string) error {
	ds, err := s.GetDataSource(ctx, id)
	if err != nil {
		return err
	}

	ds.Status = types.DataSourceStatusPaused
	if err := s.dsRepo.UpdateStatus(ctx, ds.ID, ds.Status); err != nil {
		logger.Errorf(ctx, "failed to pause data source: %v", err)
		return err
	}

	// Remove cron schedule
	s.scheduler.Remove(id)

	logger.Infof(ctx, "data source paused: id=%s", id)
	recordKBActivity(ctx, s.audit, ds.TenantID, ds.KnowledgeBaseID, types.AuditActionDataSourcePaused,
		"data_source", ds.ID, types.AuditOutcomeSuccess, map[string]any{"name": ds.Name, "type": ds.Type})
	return nil
}

// ResumeDataSource resumes a paused data source
func (s *DataSourceService) ResumeDataSource(ctx context.Context, id string) error {
	ds, err := s.GetDataSource(ctx, id)
	if err != nil {
		return err
	}
	if e := checkFeishuSourceOwner(ctx, ds); e != nil {
		return e
	}
	if _, err = s.bindFeishuSource(ctx, ds); err != nil {
		return err
	}
	if datasource.LegacyFeishuSyncSuspended(ds.Type) {
		return datasource.ErrLegacyFeishuSyncSuspended
	}
	if err := datasource.ValidateSyncSchedule(ds.SyncSchedule); err != nil {
		return err
	}

	ds.Status = types.DataSourceStatusActive
	if err := s.dsRepo.UpdateStatus(ctx, ds.ID, ds.Status); err != nil {
		logger.Errorf(ctx, "failed to resume data source: %v", err)
		return err
	}

	// Re-register cron schedule
	if err := s.scheduler.AddOrUpdate(ds); err != nil {
		logger.Warnf(ctx, "failed to re-register cron for ds=%s: %v", ds.ID, err)
	}

	logger.Infof(ctx, "data source resumed: id=%s", id)
	recordKBActivity(ctx, s.audit, ds.TenantID, ds.KnowledgeBaseID, types.AuditActionDataSourceResumed,
		"data_source", ds.ID, types.AuditOutcomeSuccess, map[string]any{"name": ds.Name, "type": ds.Type})
	return nil
}

// GetSyncLogs retrieves sync history for a data source
func (s *DataSourceService) GetSyncLogs(
	ctx context.Context,
	dsID string,
	limit int,
	offset int,
) ([]*types.SyncLog, error) {
	logs, err := s.syncLogRepo.FindByDataSource(ctx, dsID, limit, offset)
	if err != nil {
		logger.Errorf(ctx, "failed to get sync logs: %v", err)
		return nil, err
	}
	return logs, nil
}

// GetSyncLog retrieves a specific sync log entry
func (s *DataSourceService) GetSyncLog(ctx context.Context, syncLogID string) (*types.SyncLog, error) {
	log, err := s.syncLogRepo.FindByID(ctx, syncLogID)
	if err != nil {
		return nil, err
	}
	return log, nil
}

// ProcessSync handles the actual sync operation (called by asynq task)
func (s *DataSourceService) processSyncAttempt(ctx context.Context, task *asynq.Task) (runErr error) {
	var payload types.DataSourceSyncPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		logger.Errorf(ctx, "failed to unmarshal sync payload: %v", err)
		return err
	}
	ctx = payload.Initiator.Apply(ctx)
	taskID, _ := asynq.GetTaskID(ctx)
	ctx = withKBActivityTask(ctx, taskID, payload.Trigger)

	logger.Infof(
		ctx,
		"processing data source sync: ds=%s syncLog=%s",
		payload.DataSourceID,
		payload.SyncLogID,
	)

	// Get data source
	ds, err := s.GetDataSource(ctx, payload.DataSourceID)
	if err != nil {
		logger.Warnf(
			ctx,
			"data source not found (likely deleted), cancelling sync: ds=%s err=%v",
			payload.DataSourceID,
			err,
		)
		if syncLog, slErr := s.syncLogRepo.FindByID(ctx, payload.SyncLogID); slErr == nil &&
			syncLog != nil {
			syncLog.Status = types.SyncLogStatusCanceled
			syncLog.FinishedAt = timePtr(time.Now().UTC())
			syncLog.ErrorMessage = "data source has been deleted"
			// Deletion owns cancellation; a deleted datasource cannot be written
			// by the old worker's snapshot.
		}
		return nil
	}

	// Re-mark after the authoritative source load as well: a transient failure
	// in the wrapper's optional early read must never create an unguarded path.
	if types.IsGeneralSyncWorker(ctx) && types.FeishuConnectorType(ds.Type) {
		return errors.Join(asynq.SkipRetry, types.ErrGeneralSyncCapacityReserved)
	}
	marked := feishusafety.LegacyContext(ctx, ds.Type, ds.ID)
	if feishusafety.Scoped(marked) {
		fingerprint, err := feishusafety.SourceConfigFingerprint(
			ds.ID,
			ds.KnowledgeBaseID,
			ds.Type,
			ds.LegacyAccessState,
			ds.TenantID,
			ds.Config,
		)
		if err != nil {
			return err
		}
		execution, ok := types.SyncExecutionFromContext(ctx)
		if !ok {
			return types.ErrStaleSyncExecution
		}
		marked, _, err = feishusynccontrol.BindApprovedSource(marked, ds.ID, fingerprint)
		if err != nil {
			if manager := feishusynccontrol.Recovery(); manager != nil && manager.AutomaticServiceManaged() &&
				errors.Is(err, feishusynccontrol.ErrNotReady) {
				return err
			}
			return errors.Join(asynq.SkipRetry, err)
		}
		marked = feishusafety.WithRecoveryExecution(
			marked,
			fingerprint,
			execution.SyncLogID,
			execution.Generation,
		)
	}
	if feishusafety.Scoped(marked) && !feishusafety.Scoped(ctx) {
		localCtx, cancel := context.WithCancel(marked)
		untrack := feishusynccontrol.Track(cancel)
		defer untrack()
		defer cancel()
		ctx = localCtx
	} else {
		ctx = marked
	}
	// Connector/parse/version errors belong to this source and retain normal
	// task retry. Global transport/controller failures own the safety trip; a
	// failed task must neither overwrite its first cause nor stop unrelated sources.
	// Get sync log
	syncLog, err := s.syncLogRepo.FindByID(ctx, payload.SyncLogID)
	if err != nil {
		logger.Errorf(ctx, "failed to get sync log: %v", err)
		return err
	}
	if datasource.LegacyFeishuSyncSuspended(ds.Type) {
		// ProcessSync already holds the DB execution fence. Terminally reject old
		// queued/retry deliveries before any connector, KB write or cleanup call.
		// Preserve the original cursor, last successful sync and result snapshot.
		syncLog.Status = types.SyncLogStatusFailed
		syncLog.FinishedAt = timePtr(time.Now().UTC())
		syncLog.ErrorMessage = datasource.ErrLegacyFeishuSyncSuspended.Error()
		ds.Status = types.DataSourceStatusPaused
		ds.ErrorMessage = syncLog.ErrorMessage
		if err := s.writeSyncExecution(ctx, ds, syncLog, true); err != nil {
			return err
		}
		return errors.Join(asynq.SkipRetry, datasource.ErrLegacyFeishuSyncSuspended)
	}
	if !datasource.LegacyFeishuSourceAllowed(ds.Type, ds.ID) {
		// The execution fence owns this cancellation. Keep source health,
		// cursor and schedule intact; do not retry excluded deliveries.
		syncLog.Status = types.SyncLogStatusCanceled
		syncLog.FinishedAt = timePtr(time.Now().UTC())
		syncLog.ErrorMessage = datasource.ErrLegacyFeishuSourceNotAllowed.Error()
		return s.writeSyncExecution(ctx, ds, syncLog, true)
	}
	if err := feishusafety.Check(ctx); err != nil {
		syncLog.Status = types.SyncLogStatusCanceled
		syncLog.FinishedAt = timePtr(time.Now().UTC())
		syncLog.ErrorMessage = "Feishu safety gate closed; checkpoint retained"
		return s.writeSyncExecution(ctx, ds, syncLog, true)
	}
	// A scheduled delivery may have been queued before the user paused the
	// source. Recheck at execution; explicit manual sync keeps its old contract.
	if payload.Trigger == "schedule" && !ds.AutoSyncEnabled() {
		syncLog.Status = types.SyncLogStatusCanceled
		syncLog.FinishedAt = timePtr(time.Now().UTC())
		syncLog.ErrorMessage = "Scheduled sync disabled before execution"
		return s.writeSyncExecution(ctx, ds, syncLog, true)
	}

	ctx, err = s.bindFeishuSource(ctx, ds)
	if err != nil {
		if legacyFetchNeedsHold(err) {
			if restrictionErr := s.legacySourceUncertain(ctx, ds, true); restrictionErr != nil {
				err = errors.Join(err, restrictionErr)
			}
		}
		return s.failSyncAttempt(ctx, ds, syncLog, err, feishuSourceBindingFailureMessage(err))
	}
	kb, kbErr := s.kbService.GetKnowledgeBaseByID(ctx, ds.KnowledgeBaseID)
	if kbErr != nil {
		if !errors.Is(kbErr, apprepo.ErrKnowledgeBaseNotFound) {
			return kbErr
		}
		logger.Warnf(ctx, "knowledge base not found (likely deleted), cancelling sync: kb=%s "+
			"ds=%s err=%v",
			ds.KnowledgeBaseID, payload.DataSourceID, kbErr)
		syncLog.Status = types.SyncLogStatusCanceled
		syncLog.FinishedAt = timePtr(time.Now().UTC())
		syncLog.ErrorMessage = "knowledge base has been deleted"
		return s.writeSyncExecution(ctx, ds, syncLog, true)
	}

	ctx, err = access.WithKBTaskWrite(ctx, kb, ds.TenantID)
	if err != nil {
		return fmt.Errorf("%w: data source KB does not belong to its tenant", asynq.SkipRetry)
	}
	wasPaused := ds.Status == types.DataSourceStatusPaused

	// Get connector
	connector, err := s.connectorRegistry.Get(ds.Type)
	if err != nil {
		logger.Errorf(ctx, "connector not found: type=%s", ds.Type)
		return s.failSyncAttempt(ctx, ds, syncLog, err, "Connector not found")
	}
	// Reuse platform-managed Feishu credentials within this single sync attempt
	// so multi-document syncs avoid N+1 DB lookups while preserving per-run freshness.
	ctx = feishuCore.WithSystemCredentialScope(ctx)

	// Parse configuration
	config, err := ds.ParseConfig()
	if err != nil {
		logger.Errorf(ctx, "failed to parse config: %v", err)
		return s.failSyncAttempt(ctx, ds, syncLog, err, "Invalid configuration")
	}
	// Surface the KB's multimodal/VLM state to the connector so it only extracts
	// embedded images for OCR when the KB can actually ingest them (never persisted).
	config.MultimodalEnabled = kb.IsMultimodalEnabled()
	ctx, err = s.withWikiIdentityHistory(ctx, ds, config)
	if err != nil {
		return s.failSyncAttempt(ctx, ds, syncLog, err, "Wiki identity history unavailable")
	}

	// Streaming path: connectors that support it interleave fetch→ingest→
	// checkpoint so a large sync bounds memory and resumes after a timeout
	// instead of restarting (Tencent/WeKnora#2136). Others fall back below.
	if sc, ok := connector.(datasource.StreamingConnector); ok {
		return s.processSyncStreaming(ctx, sc, ds, syncLog, config, payload, wasPaused)
	}
	if legacyWikiDrive(ds.Type) {
		policy, policyErr := ds.ParseDocumentDeferrals()
		if policyErr != nil || len(policy) > 0 {
			return s.failSyncAttempt(ctx, ds, syncLog,
				errors.New("document deferrals require the streaming admission path"),
				"Document policy cannot be honored")
		}
	}

	// Fetch items based on sync mode
	var items []types.FetchedItem
	var nextCursor *types.SyncCursor
	var fetchErr error

	sourceCursor, cursorErr := ds.ParseSyncCursor()
	if cursorErr != nil {
		return s.failSyncAttempt(ctx, ds, syncLog, cursorErr, "Invalid cursor")
	}
	if bridge, ok := connector.(interface {
		WithSinkOwnershipCursor(*types.SyncCursor, []types.SourceSinkOwner) (*types.SyncCursor, error)
	}); ok && ordinarySyncSource(ds) {
		owners, supported := s.knowledgeService.GetRepository().(interface {
			ListSourceSinkOwners(context.Context, *types.DataSource) ([]types.SourceSinkOwner, error)
		})
		if !supported {
			return errors.New("source sink ownership repository unavailable")
		}
		inventory, err := owners.ListSourceSinkOwners(ctx, ds)
		if err != nil {
			return err
		}
		sourceCursor, err = bridge.WithSinkOwnershipCursor(sourceCursor, inventory)
		if err != nil {
			return err
		}
	}
	if payload.ForceFull || ds.SyncMode == types.SyncModeFull {
		if full, ok := connector.(datasource.FullSyncWithCursor); ok {
			items, nextCursor, fetchErr = full.FetchAllFromCursor(ctx, config, config.ResourceIDs, sourceCursor)
		} else {
			items, fetchErr = connector.FetchAll(ctx, config, config.ResourceIDs)
		}
		logger.Infof(ctx, "full sync fetched %d items", len(items))
	} else {
		// Incremental sync
		items, nextCursor, fetchErr = connector.FetchIncremental(ctx, config, sourceCursor)
		logger.Infof(ctx, "incremental sync fetched %d items", len(items))
	}

	var fetchWarnings []string
	var partialFetch *datasource.PartialFetchError
	if errors.As(fetchErr, &partialFetch) {
		fetchWarnings = partialFetch.Details
		fetchErr = nil
	}

	if fetchErr != nil {
		// Persist connector cursor even when fetch failed so transient outages
		if legacyFetchNeedsHold(fetchErr) {
			if err := s.legacySourceUncertain(ctx, ds, true); err != nil {
				fetchErr = errors.Join(fetchErr, err)
			}
		}
		// (e.g. RSS feed downtime) do not force a full re-ingest on recovery.
		if nextCursor != nil && !isFeishuAdmissionSource(ds.Type) && !ordinarySyncSource(ds) {
			if cursorJSON, cerr := nextCursor.ToJSON(); cerr == nil {
				ds.LastSyncCursor = cursorJSON
			}
		}
		logger.Errorf(ctx, "fetch operation failed: %v", fetchErr)
		return s.failSyncAttempt(ctx, ds, syncLog, fetchErr, fmt.Sprintf("Fetch failed: %v", fetchErr))
	}

	// Process fetched items and write to knowledge base
	result := &types.SyncResult{
		Total: len(items),
	}

	// Set tenant context so KnowledgeService can resolve tenant info correctly
	ctx = context.WithValue(ctx, types.TenantIDContextKey, ds.TenantID)

	tenant, err := s.tenantRepo.GetTenantByID(ctx, ds.TenantID)
	if err != nil {
		logger.Errorf(ctx, "failed to get tenant info: %v", err)
		return err
	}
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)

	// Auto-tag: find or create a tag for this data source so synced items are easily identifiable
	autoTagIDs := s.resolveAutoTagIDs(ctx, ds)

	// An oversized DingTalk upload cannot shrink by replaying this task. Count
	// those failures separately so they stay visible without failing the run,
	// which would cool down later scheduled syncs.
	nonBlockingOversized := 0
	var unaccepted []error
	for _, item := range items {
		if err := s.checkSyncExecution(ctx); err != nil {
			return err
		}
		item := item
		if err := s.applyFetchedItem(withKBActivitySuppressed(ctx), ds, &item, autoTagIDs, result); err != nil {
			if !ordinarySyncSource(ds) || errors.Is(err, types.ErrStaleSyncExecution) || ctx.Err() != nil {
				return s.recordUnacceptedSync(ctx, ds, syncLog, result, err, wasPaused)
			}
			unaccepted = append(unaccepted, err)
		}
		if oversizedDingTalkDownload(&item) {
			nonBlockingOversized++
		}
	}

	// Keep the connector's previous deletion baseline until every item is
	// accepted. Successful siblings are durable candidates, not model replays.
	if len(unaccepted) > 0 {
		return s.recordUnacceptedSync(ctx, ds, syncLog, result, errors.Join(unaccepted...), wasPaused)
	}
	resultJSON, _ := result.ToJSON()
	if err := allFetchedItemsFailedError(result); err != nil && nonBlockingOversized != result.Failed {
		logger.Errorf(ctx, "data source sync failed while processing fetched items: %v", err)
		if temporary := temporarySyncItemFailure(result); temporary != nil {
			return s.recordUnacceptedSync(ctx, ds, syncLog, result, errors.Join(err, temporary), wasPaused)
		}
		if writeErr := s.updateSyncRunResult(ctx, ds, syncLog, result, resultJSON,
			types.SyncLogStatusFailed, err.Error(), wasPaused); writeErr != nil {
			return writeErr
		}
		return errors.Join(asynq.SkipRetry, err)
	}

	// Update cursor for next incremental sync
	if nextCursor != nil {
		cursorJSON, _ := nextCursor.ToJSON()
		ds.LastSyncCursor = cursorJSON
	}

	ds.LastSyncAt = timePtr(time.Now().UTC())
	syncStatus := types.SyncLogStatusSuccess
	syncErrorMessage := ""
	if len(fetchWarnings) > 0 {
		syncStatus = types.SyncLogStatusPartial
		syncErrorMessage = fmt.Sprintf("Some feeds failed: %s", strings.Join(fetchWarnings, "; "))
		for _, w := range fetchWarnings {
			result.Errors = append(result.Errors, types.SyncItemError{Message: w})
		}
		resultJSON, _ = result.ToJSON()
	}
	if result.Failed > 0 {
		// Per-document failures flip the sync to partial so the drawer shows
		// which docs didn't make it (mirrors the streaming path). Deletion
		// failures additionally only retry on a later full sync.
		syncStatus = types.SyncLogStatusPartial
		if syncErrorMessage != "" {
			syncErrorMessage += "; "
		}
		syncErrorMessage += fmt.Sprintf("%d document(s) failed to sync", result.Failed)
		if result.DeletionFailed > 0 {
			syncErrorMessage += fmt.Sprintf(
				"; %d deletion failure(s) will only retry on the next full sync", result.DeletionFailed)
		}
	}
	if err := s.updateSyncRunResult(ctx, ds, syncLog, result, resultJSON,
		syncStatus, syncErrorMessage, wasPaused); err != nil {
		return err
	}

	logger.Infof(ctx, "data source sync completed: ds=%s created=%d updated=%d deleted=%d",
		payload.DataSourceID, syncLog.ItemsCreated, syncLog.ItemsUpdated, syncLog.ItemsDeleted)

	return nil
}

// resolveAutoTagIDs finds or creates the per-data-source tag applied to every
// synced item so results are identifiable in the KB. A tag failure is
// non-fatal: the sync proceeds untagged.
func (s *DataSourceService) resolveAutoTagIDs(ctx context.Context, ds *types.DataSource) []string {
	autoTagIDs := []string{}
	if autoTag, tagErr := s.tagService.FindOrCreateTagByName(ctx, ds.KnowledgeBaseID, ds.Name); tagErr != nil {
		logger.Warnf(ctx, "failed to find/create auto-tag %q: %v (proceeding without tag)", ds.Name, tagErr)
	} else if autoTag != nil {
		autoTagIDs = append(autoTagIDs, autoTag.ID)
		logger.Infof(ctx, "using auto-tag %q (id=%s) for data source sync", ds.Name, autoTag.ID)
	}
	return autoTagIDs
}

// maxSyncResultErrors bounds the per-item error sample retained in
// SyncResult.Errors. That slice is persisted as jsonb and returned in every
// sync-log list response, so an unbounded list on a sync that fails thousands of
// documents means multi-MB DB rows and payloads. The accurate failure count
// lives in SyncResult.Failed (a bounded int); this list only keeps a sample for
// display (Tencent/WeKnora#2136 / #1262).
const maxSyncResultErrors = 100

// recordSyncError appends an error sample to result.Errors, capped at
// maxSyncResultErrors. Callers still increment result.Failed for the exact count.
func recordSyncError(result *types.SyncResult, item types.SyncItemError) {
	if len(result.Errors) < maxSyncResultErrors {
		result.Errors = append(result.Errors, item)
	}
}

// fetchFailureSyncError maps a connector error item into a structured, user-
// facing sample. Connectors that classify their errors (Feishu) provide a stable
// i18n code + params via metadata so the frontend localises it to the viewer's
// language; the raw status/body/log_id never leaves the server logs. Connectors
// without codes keep the raw text as a Message fallback. Best practice per
// Airbyte/Fivetran/Onyx: humanised, actionable, localised UI; raw detail in logs.
func fetchFailureSyncError(item *types.FetchedItem, rawMsg string) types.SyncItemError {
	e := types.SyncItemError{Title: item.Title}
	if code := item.Metadata["error_reason_code"]; code != "" {
		e.Code = code
		if v := item.Metadata["error_reason_code_value"]; v != "" {
			e.Params = map[string]string{"code": v}
		}
		e.Message = item.Metadata["error_reason"] // fallback if the client lacks the key
	} else {
		e.Message = rawMsg
	}
	for _, key := range []string{
		"feishu_http_status", "feishu_api_code", "feishu_operation", "feishu_request_id_hash",
	} {
		if value := item.Metadata[key]; value != "" {
			if e.Params == nil {
				e.Params = map[string]string{}
			}
			e.Params[key] = value
		}
	}
	return e
}

// applyFetchedItem writes a single fetched item into the knowledge base and
// updates result counters. It is the shared core of the batch loop and the
// streaming handler so item classification (deleted / empty / ingest outcome)
// stays identical across both fetch paths.
func (s *DataSourceService) applyFetchedItem(
	ctx context.Context, ds *types.DataSource, item *types.FetchedItem,
	tagIDs []string, result *types.SyncResult,
) error {
	if item.Metadata["failure_stage"] == "fetch_document" &&
		item.Metadata["feishu_error_category"] == "content_refused" &&
		item.Metadata["error_reason_code"] == "office_encrypted" {
		return s.rejectEncryptedSyncItem(ctx, ds, item, result, officeguard.NewEncryptedError())
	}
	if item.IsDeleted {
		if safeLegacyIncrementalEnabled() && legacyWikiDrive(ds.Type) {
			result.Failed++
			result.DeletionFailed++
			err := s.legacyMissingItem(ctx, ds, item)
			var local *datasource.DocumentFailureError
			if errors.As(err, &local) {
				recordSyncError(result, types.SyncItemError{
					Title: item.Title, Code: local.Code,
					Message: "Source document is isolated pending access verification; siblings continue syncing",
				})
				return err
			}
			return &dataSourceIngestError{cause: err}
		}
		if !ds.SyncDeletions {
			// Sync deletion disabled: neither count nor delete.
			return nil
		}
		if item.ExternalID == "" {
			logger.Warnf(ctx, "skipping deletion for item %q: empty external_id", item.Title)
			result.Skipped++
			return nil
		}
		if ordinarySyncSource(ds) {
			if deleted, err := s.deleteOrdinaryItem(ctx, ds, item); err != nil {
				result.Failed++
				result.DeletionFailed++
				recordSyncError(result,
					types.SyncItemError{
						Title:   item.Title,
						Code:    "deletion_failed",
						Message: "Deletion not accepted; previous cursor retained",
					})
				return &dataSourceIngestError{cause: err}
			} else if deleted {
				result.Deleted++
			} else {
				result.Skipped++
			}
			return nil
		}
		// Perform real KB deletion, scoped to items owned by this data source
		// so identical external IDs from different data sources cannot collide.
		repo := s.knowledgeService.GetRepository()
		existing, lookupErr := repo.FindByDataSourceExternalID(
			ctx, ds.TenantID, ds.KnowledgeBaseID, ds.ID, item.ExternalID,
		)
		if lookupErr != nil {
			logger.Errorf(ctx, "failed to find deleted knowledge for external_id=%s (ds=%s, kb=%s): %v",
				item.ExternalID, ds.ID, ds.KnowledgeBaseID, lookupErr)
			result.Failed++
			result.DeletionFailed++
			recordSyncError(result, types.SyncItemError{
				Title:   item.Title,
				Code:    "deletion_lookup_failed",
				Message: "Failed to look up the item before deletion; see server logs",
			})
			if isFeishuAdmissionSource(ds.Type) || ordinarySyncSource(ds) {
				return &dataSourceIngestError{cause: lookupErr}
			}
			return nil
		}
		if existing == nil {
			// Deletion is idempotent: the source item may already have been
			// removed manually or by an earlier sync.
			result.Skipped++
			return nil
		}
		if deleteErr := s.knowledgeService.DeleteKnowledge(ctx, existing.ID); deleteErr != nil {
			// The cursor is already past this item, so a failed deletion normally
			// retries only on a later full sync. Counted separately so the
			// sync-log message can warn the operator about this gap.
			result.Failed++
			result.DeletionFailed++
			logger.Errorf(ctx, "failed to delete knowledge %s for external_id=%s (ds=%s): %v",
				existing.ID, item.ExternalID, ds.ID, deleteErr)
			recordSyncError(result, types.SyncItemError{
				Title:   item.Title,
				Code:    "deletion_failed",
				Message: "Deletion failed; see server logs",
			})
			if isFeishuAdmissionSource(ds.Type) || ordinarySyncSource(ds) {
				return &dataSourceIngestError{cause: deleteErr}
			}
			return nil
		}
		if herr := repo.HardDeleteKnowledge(ctx, ds.TenantID, existing.ID); herr != nil {
			result.Failed++
			result.DeletionFailed++
			logger.Errorf(ctx, "failed to hard-delete knowledge %s for external_id=%s (ds=%s): %v",
				existing.ID, item.ExternalID, ds.ID, herr)
			recordSyncError(result, types.SyncItemError{
				Title:   item.Title,
				Code:    "deletion_failed",
				Message: "Deletion failed; see server logs",
			})
			if isFeishuAdmissionSource(ds.Type) || ordinarySyncSource(ds) {
				return &dataSourceIngestError{cause: herr}
			}
			return nil
		}
		result.Deleted++
		return nil
	}

	if len(item.Content) == 0 && item.URL == "" && !isEmptyGitLabFile(ds, item) {
		// Check if this is an error item from the connector (failed to fetch content)
		if errMsg, hasErr := item.Metadata["error"]; hasErr {
			if legacyItemNeedsHold(item) {
				if err := s.restrictFailedFeishuItem(ctx, ds, item); err != nil {
					return &dataSourceIngestError{cause: err}
				}
			}
			logger.Warnf(
				ctx,
				"item %q (external_id=%s) fetch failed: %s",
				item.Title,
				item.ExternalID,
				errMsg,
			)
			result.Failed++
			recordSyncError(result, fetchFailureSyncError(item, errMsg))
			if code := feishuDocumentFetchFailureCode(ds, item); code != "" {
				if err := s.checkSyncExecution(ctx); err != nil {
					return err
				}
				return &datasource.DocumentFailureError{Code: code}
			}
			if isFeishuAdmissionSource(ds.Type) || (ordinarySyncSource(ds) && !oversizedDingTalkDownload(item)) {
				return &dataSourceIngestError{cause: errors.New("source item fetch failed")}
			}
		} else {
			logger.Infof(ctx, "skipping item %q (external_id=%s): no content or URL", item.Title, item.ExternalID)
			result.Skipped++
		}
		return nil
	}

	isUpdate, err := s.ingestItem(ctx, ds, item, tagIDs)
	var recoveredDuplicate *types.DuplicateKnowledgeError
	if item.AutoRecovered && (err == nil || errors.As(err, &recoveredDuplicate)) {
		result.AutoRecovered++
	}
	if err != nil {
		var fence *apprepo.LegacyFenceError
		if errors.As(err, &fence) && fence.Reason == "resource_deleted_by_user" {
			result.Skipped++
			return nil
		}
		var dupErr *types.DuplicateKnowledgeError
		switch {
		case errors.As(err, &dupErr):
			// Duplicate file/URL is not a failure — count as skipped.
			logger.Infof(
				ctx,
				"item %q (external_id=%s) already exists, skipping",
				item.Title,
				item.ExternalID,
			)
			result.Skipped++
		case officeguard.IsEncryptedError(err):
			return s.rejectEncryptedSyncItem(ctx, ds, item, result, err)
		case item.Metadata["embedded_image"] == "true":
			// An image extracted from a document for OCR is a best-effort
			// enrichment, not the document itself. If the KB cannot ingest it
			// (VLM/object-storage not configured for images, or a transient error),
			// skip it rather than failing the whole sync: the doc body already
			// synced, and the image stays in SubtreeKeep for a later retry once the
			// KB is configured.
			logger.Infof(ctx, "skipping embedded image %q (external_id=%s), not ingested: %v",
				item.Title, item.ExternalID, err)
			result.Skipped++
		case errors.Is(err, ErrInvalidFileType) && isFeishuAdmissionSource(ds.Type):
			result.Failed++
			recordSyncError(
				result,
				types.SyncItemError{
					Title:   item.Title,
					Code:    "unsupported_file_type",
					Message: "Unsupported file type",
				},
			)
			if code := feishuDocumentFailureCode(ds, item, err); code != "" {
				if retainErr := s.retainVerifiedFeishuItem(ctx, ds, item); retainErr != nil {
					return &dataSourceIngestError{cause: retainErr}
				}
				if fenceErr := s.checkSyncExecution(ctx); fenceErr != nil {
					return fenceErr
				}
				return &datasource.DocumentFailureError{Code: code, Cause: err}
			}
			return nil
		default:
			logger.Warnf(
				ctx,
				"failed to ingest item %q (external_id=%s): %v",
				item.Title,
				item.ExternalID,
				err,
			)
			result.Failed++
			code := "ingest_failed"
			local := feishuDocumentFailureCode(ds, item, err)
			if local != "" {
				code = local
			}
			message := "Ingest failed; see server logs"
			if local == "" && ordinarySyncSource(ds) {
				code, message = syncItemFailure(err)
			}
			if local == "safe_staging_image_enrichment_timeout" {
				message = "Image processing exceeded the configured model request timeout; " +
					"retry after checking model capacity"
			}
			if local == "safe_staging_empty_parsed_content" {
				message = "No extractable text; add text or use a parser that supports this document's content"
			}
			if local == "safe_staging_parser_resource_limit" {
				message = "Document exceeds parser resource limits; split or simplify the source file and retry"
			}
			if local == "source_snapshot_changed" {
				message = "Document changed during verification; progress retained for the next sync"
			}
			var sourceFence *apprepo.LegacyFenceError
			if local == "source_verification_unavailable" && errors.As(err, &sourceFence) &&
				sourceFence.Reason == "latest_source_baseline_expired" {
				message = "Source verification exceeded its freshness window; " +
					"document remains unpublished for bounded retry"
			}
			recordSyncError(result, types.SyncItemError{
				Title: item.Title, Code: code, Message: message,
			})
			if local != "" {
				if err := s.retainVerifiedFeishuItem(ctx, ds, item); err != nil {
					return &dataSourceIngestError{cause: err}
				}
				if fenceErr := s.checkSyncExecution(ctx); fenceErr != nil {
					return fenceErr
				}
				return &datasource.DocumentFailureError{Code: local, Cause: err}
			}
			if isFeishuAdmissionSource(ds.Type) || ordinarySyncSource(ds) {
				return &dataSourceIngestError{cause: err}
			}
		}
	} else if isUpdate {
		result.Updated++
	} else {
		result.Created++
	}
	return nil
}

// streamStartCursor decides which cursor a streaming fetch should resume from.
// A user-triggered full sync on its first attempt drops the cursor so every
// item is re-fetched; a retried full sync (attempt > 0) and every incremental
// sync resume from the last persisted checkpoint so a timed-out run converges
// instead of restarting from scratch.
func streamStartCursor(ds *types.DataSource, forceFull bool, attempt int) (*types.SyncCursor, error) {
	if forceFull && attempt == 0 {
		return nil, nil
	}
	return ds.ParseSyncCursor()
}

// streamSyncHandler adapts a streaming fetch to the knowledge-base ingest path.
// Emit ingests each item as it arrives (bounding memory) and Checkpoint persists
// the connector cursor plus live progress counts at page boundaries.
type streamSyncHandler struct {
	svc          *DataSourceService
	ds           *types.DataSource
	config       *types.DataSourceConfig
	tagIDs       []string
	result       *types.SyncResult
	syncLog      *types.SyncLog
	ingestErr    error
	observations map[string]bool
}

// Emit stops before confirming unaccepted Feishu work. A latched failure
// also protects against connectors that ignore an Emit error. Other connector
// classification behavior remains unchanged.
func (h *streamSyncHandler) Emit(ctx context.Context, item types.FetchedItem) error {
	if err := h.svc.checkSyncExecution(ctx); err != nil {
		return err
	}
	if h.ingestErr != nil {
		return h.ingestErr
	}
	h.result.Total++
	if h.ds.Type == types.ConnectorTypeGitLab {
		if h.observations == nil {
			h.observations = map[string]bool{}
		}
		h.observations["gitlab_seen:"+item.ExternalID] = true
	}
	failedBefore := h.result.Failed
	err := h.svc.applyFetchedItem(withKBActivitySuppressed(ctx), h.ds, &item, h.tagIDs, h.result)
	if h.ds.Type == types.ConnectorTypeGitLab && item.Metadata["gitlab_commit_sha"] != "" {
		if err == nil && h.result.Failed > failedBefore {
			err = errors.New("source item declined before admission")
		}
		if err != nil && !gitLabGlobalIngestFailure(err) {
			// A committed failure receipt owns this file before the project cursor
			// may advance. Other files continue; no failed item is called accepted.
			retained := h.retainGitLabFailure(ctx, item, err)
			if retained == nil {
				return nil
			}
			err = retained
		} else if err == nil {
			if repo, ok := h.svc.dsRepo.(gitLabFailureRepository); ok {
				state := "accepted"
				if item.IsDeleted {
					state = "deleted"
				}
				err = repo.ResolveGitLabItemFailure(ctx, h.ds, item.ExternalID, state)
			} else {
				err = errors.New("durable GitLab failure repository unavailable")
			}
		}
	}
	var documentErr *datasource.DocumentFailureError
	if errors.As(err, &documentErr) {
		return err
	}
	h.ingestErr = err
	if err == nil {
		_, h.ingestErr = h.svc.drainSourceDocumentReparse(ctx, h.ds, h.config, h.tagIDs, nil)
	}
	return h.ingestErr
}

// Checkpoint persists the connector cursor onto the data source and mirrors the
// running counts into the sync log so progress survives a crash and the UI can
// reflect a long sync mid-flight instead of jumping from 0 to done.
func (h *streamSyncHandler) Checkpoint(ctx context.Context, cursor *types.SyncCursor) error {
	if h.ingestErr != nil {
		return h.ingestErr
	}
	if _, err := h.svc.drainSourceDocumentReparse(ctx, h.ds, h.config, h.tagIDs, nil); err != nil {
		h.ingestErr = err
		return err
	}
	if cursor == nil {
		return nil
	}
	cursorJSON, err := cursor.ToJSON()
	if err != nil {
		return err
	}
	previous := h.ds.LastSyncCursor
	h.ds.LastSyncCursor = cursorJSON

	// A checkpoint write is part of durable admission, not best-effort progress.
	h.syncLog.ItemsTotal = h.result.Total
	h.syncLog.ItemsCreated = h.result.Created
	h.syncLog.ItemsUpdated = h.result.Updated
	h.syncLog.ItemsDeleted = h.result.Deleted
	h.syncLog.ItemsSkipped = h.result.Skipped
	h.syncLog.ItemsFailed = h.result.Failed
	h.syncLog.Result, _ = h.result.ToJSON()
	h.ds.LastSyncResult = h.syncLog.Result
	if err := h.svc.writeSyncExecution(ctx, h.ds, h.syncLog, false); err != nil {
		h.ds.LastSyncCursor = previous
		if isFeishuAdmissionSource(h.ds.Type) {
			h.ingestErr = &dataSourceIngestError{cause: err}
			return h.ingestErr
		}
		return err
	}
	return nil
}

// streamingFetch dispatches to FetchFullStream when a connector can re-fetch
// every item while keeping the stored cursor as the deletion baseline. Other
// streaming connectors keep FetchStream, including force-full runs that drop
// the cursor on the first attempt via streamStartCursor.
func streamingFetch(
	ctx context.Context,
	sc datasource.StreamingConnector,
	config *types.DataSourceConfig,
	forceFull bool,
	startCursor, fullBaseline *types.SyncCursor,
	h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	if forceFull {
		if full, ok := sc.(datasource.FullStreamingConnector); ok {
			return full.FetchFullStream(ctx, config, fullBaseline, h)
		}
	}
	return sc.FetchStream(ctx, config, startCursor, h)
}

// processSyncStreaming runs a sync through a StreamingConnector, ingesting each
// item as it arrives and checkpointing progress so the run is memory-bounded and
// resumable after a timeout.
func (s *DataSourceService) processSyncStreaming(
	ctx context.Context, sc datasource.StreamingConnector,
	ds *types.DataSource, syncLog *types.SyncLog,
	config *types.DataSourceConfig, payload types.DataSourceSyncPayload, wasPaused bool,
) error {
	if payload.ReconciliationPolicyID != "" {
		if _, ok := sc.(datasource.FullStreamingConnector); !ok {
			return errors.Join(asynq.SkipRetry, feishusynccontrol.ErrRecoveryRejected)
		}
	}
	// Tenant + auto-tag setup must precede fetching because the stream ingests
	// each item on the fly.
	ctx = context.WithValue(ctx, types.TenantIDContextKey, ds.TenantID)
	tenant, err := s.tenantRepo.GetTenantByID(ctx, ds.TenantID)
	if err != nil {
		logger.Errorf(ctx, "failed to get tenant info: %v", err)
		return err
	}
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)

	autoTagIDs := s.resolveAutoTagIDs(ctx, ds)

	forceFull := payload.ForceFull || ds.SyncMode == types.SyncModeFull ||
		(safeLegacyIncrementalEnabled() && legacyWikiDrive(ds.Type) && ds.LegacyAccessState == "hold")
	attempt, _ := asynq.GetRetryCount(ctx)
	if owner, ok := types.SyncExecutionFromContext(ctx); ok {
		// Durable attempts also cover Lite/recovery, whose queue counters may
		// reset. A new generation must resume the already committed checkpoint.
		attempt = int(owner.Generation - 1)
	}
	startCursor, err := streamStartCursor(ds, forceFull, attempt)
	if err != nil {
		logger.Errorf(ctx, "failed to parse sync cursor: %v", err)
		return s.failSyncAttempt(ctx, ds, syncLog, err, "Invalid cursor")
	}

	result := &types.SyncResult{}
	handler := &streamSyncHandler{svc: s, ds: ds, config: config, tagIDs: autoTagIDs, result: result, syncLog: syncLog}
	if payload.Trigger == "document_reparse" {
		result.DocumentOnly = true
		for range 32 {
			handled, err := s.drainSourceDocumentReparse(ctx, ds, config, autoTagIDs, result)
			if err != nil {
				return err
			}
			if !handled {
				break
			}
		}
		status, message := streamingSyncOutcome(result)
		resultJSON, _ := result.ToJSON()
		return s.updateSyncRunResult(ctx, ds, syncLog, result, resultJSON, status, message, wasPaused)
	}
	if _, err := s.drainSourceDocumentReparse(ctx, ds, config, autoTagIDs, nil); err != nil {
		return err
	}

	fullBaseline := startCursor
	if forceFull {
		if _, ok := sc.(datasource.FullStreamingConnector); ok {
			baseline, cursorErr := ds.ParseSyncCursor()
			if cursorErr != nil {
				logger.Errorf(ctx, "failed to parse full-sync cursor: %v", cursorErr)
				return s.failSyncAttempt(ctx, ds, syncLog, cursorErr, "Invalid cursor")
			}
			fullBaseline = baseline
		}
	}

	nextCursor, fetchErr := streamingFetch(ctx, sc, config, forceFull, startCursor, fullBaseline, handler)
	if handler.ingestErr != nil {
		fetchErr = handler.ingestErr
	}
	if fetchErr != nil {
		var admissionErr *dataSourceIngestError
		if errors.As(fetchErr, &admissionErr) {
			return s.recordUnacceptedSync(ctx, ds, syncLog, result, fetchErr, wasPaused)
		}
		if legacyFetchNeedsHold(fetchErr) {
			if err := s.legacySourceUncertain(ctx, ds, true); err != nil {
				return s.recordUnacceptedSync(ctx, ds, syncLog, result, errors.Join(fetchErr, err), wasPaused)
			}
		}
		// Progress so far is already checkpointed onto ds.LastSyncCursor; leave
		// it in place so the Asynq retry resumes from there. Persist counts.
		logger.Errorf(ctx, "streaming fetch failed: %v", fetchErr)
		resultJSON, _ := result.ToJSON()
		if errors.Is(fetchErr, context.Canceled) || errors.Is(fetchErr, context.DeadlineExceeded) {
			return fetchErr
		}
		if safeLegacyIncrementalEnabled() && legacyWikiDrive(ds.Type) && !legacyFetchNeedsHold(fetchErr) {
			syncLog.Result = resultJSON
			syncLog.ErrorMessage = "Temporary Feishu failure; automatically retrying"
			return s.failSyncAttempt(ctx, ds, syncLog, fetchErr, syncLog.ErrorMessage)
		}
		if err := s.updateSyncRunResult(ctx, ds, syncLog, result, resultJSON,
			types.SyncLogStatusFailed, fmt.Sprintf("Fetch failed: %v", fetchErr), wasPaused); err != nil {
			return err
		}
		return errors.Join(asynq.SkipRetry, fetchErr)
	}
	if _, err := s.drainSourceDocumentReparse(ctx, ds, config, autoTagIDs, nil); err != nil {
		return err
	}

	resultJSON, _ := result.ToJSON()
	if err := feishuTraversalFailure(ctx, ds, forceFull, result); err != nil {
		logger.Errorf(ctx, "streaming sync failed while processing fetched items: %v", err)
		if temporary := temporarySyncItemFailure(result); temporary != nil {
			return s.recordUnacceptedSync(ctx, ds, syncLog, result, errors.Join(err, temporary), wasPaused)
		}
		if writeErr := s.updateSyncRunResult(ctx, ds, syncLog, result, resultJSON,
			types.SyncLogStatusFailed, err.Error(), wasPaused); writeErr != nil {
			return writeErr
		}
		return errors.Join(asynq.SkipRetry, err)
	}

	// Persist the final cursor for the next incremental sync.
	ctx = fullFeishuReconciliationContext(ctx, ds, forceFull, result)
	if nextCursor != nil {
		if cursorJSON, cerr := nextCursor.ToJSON(); cerr == nil {
			ds.LastSyncCursor = cursorJSON
		}
	}
	// Surface per-document failures as a partial sync (not silent success), so
	// the sync-log drawer's failure detail explains which docs didn't make it —
	// the visibility gap behind "status normal but not everything syncs"
	// (Tencent/WeKnora#2136). Fetch failures abort the stream before the failed
	// page is checkpointed, so the next run retries them; deletion failures are
	// past the cursor and only retry on a full sync in the normal case (see
	// applyFetchedItem).
	status, errMsg := streamingSyncOutcome(result)
	if status == types.SyncLogStatusSuccess {
		ds.LastSyncAt = timePtr(time.Now().UTC())
	}
	if err := s.updateSyncRunResult(ctx, ds, syncLog, result, resultJSON, status, errMsg, wasPaused); err != nil {
		var fence *apprepo.LegacyFenceError
		if errors.As(err, &fence) && fence.Reason == "source_reconciliation_inventory_incomplete" {
			return errors.Join(asynq.SkipRetry, err)
		}
		return err
	}
	logger.Infof(ctx, "streaming sync completed: ds=%s created=%d updated=%d deleted=%d "+
		"skipped=%d failed=%d",
		payload.DataSourceID, result.Created, result.Updated, result.Deleted, result.Skipped, result.Failed)
	return nil
}

func (s *DataSourceService) updateSyncRunResult(
	ctx context.Context,
	ds *types.DataSource,
	syncLog *types.SyncLog,
	result *types.SyncResult,
	resultJSON types.JSON,
	status string,
	errorMessage string,
	wasPaused bool,
) error {
	syncLog.ItemsTotal = result.Total
	syncLog.ItemsCreated = result.Created
	syncLog.ItemsUpdated = result.Updated
	syncLog.ItemsDeleted = result.Deleted
	syncLog.ItemsSkipped = result.Skipped
	syncLog.ItemsFailed = result.Failed
	syncLog.Status = status
	syncLog.FinishedAt = timePtr(time.Now().UTC())
	syncLog.ErrorMessage = errorMessage
	syncLog.Result = resultJSON

	if !result.DocumentOnly {
		if status == types.SyncLogStatusFailed || status == types.SyncLogStatusDeferred {
			if !wasPaused {
				ds.Status = types.DataSourceStatusError
			}
		} else if wasPaused {
			ds.Status = types.DataSourceStatusPaused
		} else {
			ds.Status = types.DataSourceStatusActive
		}
		ds.ErrorMessage = errorMessage
		ds.LastSyncResult = resultJSON
	}
	if err := s.writeSyncExecution(ctx, ds, syncLog, true); err != nil {
		return err
	}
	// The fenced repository commit may restore a fully inventoried source even
	// when every new candidate failed and the run remains failed. Reload its
	// persisted controls so those isolated failures do not leave cron disabled.
	if ds.LegacyAccessState == "hold" && types.LegacyFullReconciliation(ctx) {
		if err := s.refreshSourceSchedule(ctx, ds.ID); err != nil {
			logger.Warnf(ctx, "[Scheduler] reconciled source schedule registration failed: %v", err)
		}
	}
	action := types.AuditActionDataSourceSyncCompleted
	outcome := types.AuditOutcomeSuccess
	if status == types.SyncLogStatusFailed {
		action = types.AuditActionDataSourceSyncFailed
		outcome = types.AuditOutcomeFailed
	} else if status == types.SyncLogStatusPartial || status == types.SyncLogStatusDeferred {
		outcome = types.AuditOutcomePartial
	}
	recordKBActivity(ctx, s.audit, ds.TenantID, ds.KnowledgeBaseID, action,
		"data_source", ds.ID, outcome,
		map[string]any{
			"document_only": result.DocumentOnly,
			"name":          ds.Name, "type": ds.Type, "sync_log_id": syncLog.ID,
			"total": result.Total, "created": result.Created, "updated": result.Updated,
			"deleted": result.Deleted, "skipped": result.Skipped, "failed": result.Failed,
			"deferred": result.Deferred, "unchanged": result.Unchanged, "unsupported": result.Unsupported,
		})
	return nil
}

// oversizedDingTalkDownload reports a file the connector already refused
// because it exceeds the download cap. The item carries no body, so ingest
// counts it as a failure, but the size will not change on retry.
func oversizedDingTalkDownload(item *types.FetchedItem) bool {
	return item != nil && len(item.Content) == 0 && item.URL == "" &&
		item.Metadata["error_reason_code"] == "dingtalk_document_too_large"
}

func allFetchedItemsFailedError(result *types.SyncResult) error {
	if result == nil || result.Total == 0 {
		return nil
	}
	if result.Failed != result.Total || result.Created != 0 || result.Updated != 0 ||
		result.Deleted != 0 || result.Skipped != 0 || result.Unchanged != 0 {
		return nil
	}
	// These failures already have committed compensation owners. Keep their
	// failed counts and let normal settlement report partial, including when
	// a quiet commit retries only the pending file. Unowned failures still abort.
	if result.DurableItemFailures == result.Failed {
		return nil
	}

	detail := ""
	if len(result.Errors) > 0 {
		detail = result.Errors[0].Display()
		const maxDetailLen = 500
		if len(detail) > maxDetailLen {
			detail = detail[:maxDetailLen] + "..."
		}
	}
	if detail == "" {
		return fmt.Errorf("all fetched items failed during sync (%d/%d)", result.Failed, result.Total)
	}
	return fmt.Errorf(
		"all fetched items failed during sync (%d/%d): %s",
		result.Failed,
		result.Total,
		detail,
	)
}

// ValidateCredentials tests connectivity using raw credentials without persisting anything.
func (s *DataSourceService) ValidateCredentials(
	ctx context.Context,
	connectorType string,
	credentials map[string]interface{},
) error {
	connector, err := s.connectorRegistry.Get(connectorType)
	if err != nil {
		return err
	}
	config := &types.DataSourceConfig{
		Type:        connectorType,
		Credentials: credentials,
	}
	if err := config.ValidateFeishuCredentialMode(connectorType); err != nil {
		return err
	}
	config.StripNonSecretCredentials(connectorType)
	if err := connector.Validate(ctx, config); err != nil {
		return err
	}

	return nil
}

// Helper functions

func (s *DataSourceService) validateDataSourceConfig(ctx context.Context, ds *types.DataSource) error {
	connector, err := s.connectorRegistry.Get(ds.Type)
	if err != nil {
		return err
	}

	config, err := ds.ParseConfig()
	if err != nil {
		return datasource.ErrInvalidConfig
	}

	if _, err := config.FeishuDocumentParserOverrides(); err != nil {
		return datasource.ErrInvalidConfig
	}

	ctx, err = s.bindFeishuSource(ctx, ds)
	if err != nil {
		return err
	}
	return connector.Validate(ctx, config)
}

// ingestItem writes a single FetchedItem into the knowledge base.
// Feishu sources preserve an existing item and reconcile replay first. Other
// connectors retain their legacy replacement behavior.
//
// Routing logic:
//   - Has Content bytes → CreateKnowledgeFromFile (走完整的文档解析 pipeline)
//   - Has URL only      → CreateKnowledgeFromURL  (让 WeKnora 下载并解析)
//
// Returns (isUpdate, error) — isUpdate is true when an existing item was replaced.
func (s *DataSourceService) ingestItem(
	ctx context.Context,
	ds *types.DataSource,
	item *types.FetchedItem,
	tagIDs []string,
) (bool, error) {
	if ordinarySyncSource(ds) && getFileType(item.FileName) == "json" {
		if err := docparser.ValidateJSONContent(item.Content); err != nil {
			return false, err
		}
	}
	if cfg, e := ds.ParseConfig(); e != nil {
		return false, e
	} else if ref, e := types.ParseFeishuSourceReference(cfg); e != nil {
		return false, e
	} else if ref != nil && !safeLegacyIncrementalEnabled() {
		return false, ErrFeishuStagingRequired
	}
	// A rejected new body is still a present source, never a deletion. Inspect
	// before any legacy staging, old-version deletion or subtree reconciliation.
	if err := officeguard.ValidateBytes(ctx, item.Content, item.FileName); err != nil {
		return false, err
	}
	if safeLegacyIncrementalEnabled() && legacyWikiDrive(ds.Type) {
		writer, ok := s.knowledgeService.(interface {
			StageFeishuLegacyItem(context.Context,
				*types.DataSource,
				*types.FetchedItem,
				[]string) (*types.FeishuLegacyReceipt,
				error)
		})
		if !ok {
			return false, ErrFeishuStagingRequired
		}
		receipt, err := writer.StageFeishuLegacyItem(ctx, ds, item, tagIDs)
		if err != nil {
			var duplicate *types.DuplicateKnowledgeError
			if errors.As(err, &duplicate) && receipt != nil {
				types.AddLegacyReceipt(ctx, *receipt)
			}
			return false, err
		}
		if !legacyReceiptConfirmed(receipt) {
			return false, ErrFeishuDispatchUnconfirmed
		}
		types.AddLegacyReceipt(ctx, *receipt)
		return !receipt.Created, nil
	}
	// Channel decides the knowledge "source" label shown in the UI. Prefer the
	// connector-supplied metadata["channel"] (e.g. Feishu Drive sets it to
	// "feishu" so Drive docs share the wiki's "飞书" label instead of showing
	// "unknown" for the raw ds.Type "feishu_drive"). Fall back to ds.Type so
	// connectors that don't set metadata.channel still get a meaningful label.
	channel := ds.Type // e.g. "feishu", "notion"
	if item.Metadata != nil {
		if mc, ok := item.Metadata["channel"]; ok && mc != "" {
			channel = mc
		}
	}

	metadata := map[string]string{
		"external_id":        item.ExternalID,
		"source_resource_id": item.SourceResourceID,
		"datasource_id":      ds.ID,
	}
	// The source system's own last-modified time, when the connector supplied
	// one. The knowledge row's UpdatedAt moves on every re-parse, so this is
	// the only record of how old the document itself is.
	if !item.UpdatedAt.IsZero() {
		metadata["source_updated_at"] = item.UpdatedAt.UTC().Format(time.RFC3339)
	}
	if !item.CreatedAt.IsZero() {
		metadata["source_created_at"] = item.CreatedAt.UTC().Format(time.RFC3339)
	}
	for k, v := range item.Metadata {
		metadata[k] = v
	}

	if isFeishuAdmissionSource(ds.Type) {
		existing, err := s.knowledgeService.GetRepository().
			FindByDataSourceExternalID(ctx, ds.TenantID, ds.KnowledgeBaseID, ds.ID, item.ExternalID)
		if err != nil {
			return false, &dataSourceIngestError{cause: err}
		}
		if existing != nil {
			return false, reconcileFeishuReplay(ctx, s.knowledgeService, existing, item)
		}
	}

	if ordinarySyncSource(ds) {
		return s.ingestOrdinaryItem(ctx, ds, item, tagIDs)
	}
	isUpdate := false

	// Case 1: content already fetched → build a FileHeader from bytes and call CreateKnowledgeFromFile
	if len(item.Content) > 0 {
		fh, err := bytesToFileHeader(item.Content, item.FileName)
		if err != nil {
			return isUpdate, fmt.Errorf("build file header: %w", err)
		}
		created, createErr := s.knowledgeService.CreateKnowledgeFromFile(
			ctx,
			ds.KnowledgeBaseID,
			fh,
			metadata,
			nil,           // use KB default for multimodal
			item.FileName, // customFileName — must include extension for file-type validation
			tagIDs,        // auto-tag from data source
			channel,
			nil,
		)
		if err := createErr; err != nil {
			var dupErr *types.DuplicateKnowledgeError
			if errors.As(err, &dupErr) && dupIsSameNode(dupErr, item) {
				// Identical content is already present in the KB under THIS node's
				// own external_id, so the parent effectively exists — reconcile the
				// subtree so children removed from the doc do not linger.
				s.sweepStaleSubtree(ctx, ds, item)
			}
			return isUpdate, err
		}
		if isFeishuAdmissionSource(ds.Type) && created != nil &&
			created.ParseStatus == types.ParseStatusFailed {
			return isUpdate, ErrFeishuDispatchUnconfirmed
		}
		s.sweepStaleSubtree(ctx, ds, item)
		return isUpdate, nil
	}

	// Case 2: only a remote URL — let WeKnora handle downloading and parsing
	if item.URL != "" {
		created, err := s.knowledgeService.CreateKnowledgeFromURL(
			ctx,
			ds.KnowledgeBaseID,
			item.URL,
			item.FileName,
			"",  // auto-detect file type
			nil, // use KB default for multimodal
			item.Title,
			tagIDs, // auto-tag from data source
			channel,
			nil,
		)
		if err != nil {
			var dupErr *types.DuplicateKnowledgeError
			if errors.As(err, &dupErr) && dupIsSameNode(dupErr, item) {
				// Identical content is already present in the KB under THIS node's
				// own external_id, so the parent effectively exists — reconcile the
				// subtree so children removed from the doc do not linger.
				s.sweepStaleSubtree(ctx, ds, item)
			}
			return isUpdate, err
		}
		// URL-created knowledge has no metadata, so a later deletion could
		// never find it. Attach the datasource keys on fresh creation only;
		// the duplicate path reuses an existing row that must not be re-tagged.
		if created != nil {
			metadataBytes, mErr := json.Marshal(metadata)
			if mErr != nil {
				return isUpdate, fmt.Errorf("marshal datasource metadata: %w", mErr)
			}
			created.Metadata = types.JSON(metadataBytes)
			// Only the metadata column: the processing task is already
			// queued, and a full-row save of this snapshot could put
			// parse_status back to "pending" under a worker that has moved
			// it on, which then skips post-process and strands the row.
			if uErr := s.knowledgeService.GetRepository().UpdateKnowledgeColumn(
				ctx, created.ID, "metadata", created.Metadata,
			); uErr != nil {
				return isUpdate, fmt.Errorf("attach datasource metadata: %w", uErr)
			}
		}
		s.sweepStaleSubtree(ctx, ds, item)
		return isUpdate, nil
	}

	return isUpdate, fmt.Errorf("item has neither content nor URL")
}

// dupIsSameNode reports whether a duplicate-content error means the parent still
// exists in the KB *under this item's own external_id* — i.e. a content-dedup hit
// against this same node, so reconciling its subtree is safe. File deduplication
// keys on file_hash plus file_type (CheckKnowledgeExists), so an updated node whose rebuilt body
// happens to hash-collide with a DIFFERENT knowledge item (another node, or a
// manually-uploaded file with no external_id) would otherwise sweep this node's
// children even though its own parent row was just deleted for the update and
// never recreated — deleting those children with no parent to replace them. In
// that case the matched row's external_id differs (or is absent), so we skip the
// sweep and leave the children intact.
func dupIsSameNode(dupErr *types.DuplicateKnowledgeError, item *types.FetchedItem) bool {
	return dupErr != nil && dupErr.Knowledge != nil &&
		dupErr.Knowledge.GetMetadata()["external_id"] == item.ExternalID
}

// sweepStaleSubtree deletes STALE sub-items of item — knowledge whose external_id
// is prefixed with "<item.ExternalID>#" (e.g. attachment children of a docx node)
// that is NOT listed in item.SubtreeKeep, i.e. no longer present in the source.
//
// It runs only AFTER the parent item exists in the KB (freshly (re)created, or
// confirmed present via a duplicate-hash error), so a genuinely failed parent
// write never destroys existing children. Children still present in the source
// are preserved via SubtreeKeep even when they could not be re-ingested this
// cycle (e.g. a transient attachment download failure), so a still-present
// attachment never loses its previously-synced good copy. The "<id>#" prefix
// never matches the parent's own "<id>" external_id, so the parent is never
// self-swept.
func (s *DataSourceService) sweepStaleSubtree(
	ctx context.Context,
	ds *types.DataSource,
	item *types.FetchedItem,
) {
	if !item.ReplacesSubtree || item.ExternalID == "" {
		return
	}
	repo := s.knowledgeService.GetRepository()
	children, err := repo.FindByMetadataKeyPrefix(
		ctx,
		ds.TenantID,
		ds.KnowledgeBaseID,
		"external_id",
		types.SubtreeChildPrefix(item.ExternalID),
	)
	if err != nil {
		logger.Warnf(ctx, "failed to list subtree of external_id=%s: %v", item.ExternalID, err)
		return
	}
	if len(children) == 0 {
		return
	}
	ids := make([]string, 0, len(children))
	for _, child := range children {
		// Scope to this data source so identical external_id prefixes from
		// another connector in the same KB cannot be swept.
		if child.GetMetadata()["datasource_id"] != ds.ID {
			continue
		}
		// A child still present in the source is preserved even if it could not be
		// re-ingested this sync; only children that vanished from the source are
		// stale and swept. Every child here was selected by the external_id-prefix
		// query, so its external_id is guaranteed present and readable (a malformed
		// row could not have matched the SQL predicate), and GetMetadata resolves
		// it identically to the keep-set entries the connector built. SubtreeKeep
		// holds one entry per still-present sub-item of this node (a small set), so
		// a linear scan is cheaper than materializing a lookup map.
		if slices.Contains(item.SubtreeKeep, child.GetMetadata()["external_id"]) {
			continue
		}
		ids = append(ids, child.ID)
	}
	if len(ids) == 0 {
		return
	}
	// Batch the deletion so a node whose attachment set shrank from N pays one
	// round of the delete fan-out rather than N sequential ones.
	if derr := s.knowledgeService.DeleteKnowledgeList(ctx, ids); derr != nil {
		logger.Warnf(ctx, "failed to delete %d stale sub-item(s) of external_id=%s: %v",
			len(ids), item.ExternalID, derr)
	} else if herr := repo.HardDeleteKnowledgeList(ctx, ds.TenantID, ids); herr != nil {
		logger.Warnf(ctx, "failed to hard-delete %d stale sub-item(s) of external_id=%s: %v",
			len(ids), item.ExternalID, herr)
	}
}

// bytesToFileHeader wraps a []byte into a *multipart.FileHeader so it can be
// consumed by KnowledgeService.CreateKnowledgeFromFile.
func bytesToFileHeader(data []byte, filename string) (*multipart.FileHeader, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	// Create a form file part
	partHeader := make(textproto.MIMEHeader)
	partHeader.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, filename))
	partHeader.Set("Content-Type", "application/octet-stream")

	part, err := writer.CreatePart(partHeader)
	if err != nil {
		return nil, fmt.Errorf("create multipart part: %w", err)
	}

	if _, err := part.Write(data); err != nil {
		return nil, fmt.Errorf("write data to part: %w", err)
	}

	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("close multipart writer: %w", err)
	}

	// Parse the multipart data to get a FileHeader
	reader := multipart.NewReader(&buf, writer.Boundary())
	form, err := reader.ReadForm(int64(len(data)) + 1024)
	if err != nil {
		return nil, fmt.Errorf("read multipart form: %w", err)
	}

	files := form.File["file"]
	if len(files) == 0 {
		return nil, fmt.Errorf("no file in multipart form")
	}

	return files[0], nil
}

func timePtr(t time.Time) *time.Time {
	utc := t.UTC()
	return &utc
}
