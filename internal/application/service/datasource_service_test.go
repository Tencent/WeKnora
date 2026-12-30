package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDingTalkDraftValidatesCredentialsBeforeSyncScope(t *testing.T) {
	testDraftValidatesCredentialsBeforeSyncScope(t, types.ConnectorTypeDingTalk)
}

func TestWecomDriveDraftValidatesCredentialsBeforeSyncScope(t *testing.T) {
	testDraftValidatesCredentialsBeforeSyncScope(t, types.ConnectorTypeWecomDrive)
}

func TestWecomDriveConnectionChecksKeepConfiguredSourcePaused(t *testing.T) {
	ctx := context.Background()
	f := newSQLiteDataSourceDeleteFixture(t)
	f.ds.Type = types.ConnectorTypeWecomDrive
	config, err := (&types.DataSourceConfig{
		Type: f.ds.Type, ResourceIDs: []string{"space:team"},
	}).ToJSON()
	require.NoError(t, err)
	f.ds.Config = config
	require.NoError(t, f.dsRepo.Update(ctx, f.ds))
	registry := datasource.NewConnectorRegistry()
	svc := &DataSourceService{dsRepo: f.dsRepo, scheduler: f.scheduler, connectorRegistry: registry}
	require.NoError(t, svc.PauseDataSource(ctx, f.ds.ID))

	// A failed test followed by a successful retry must not restart cron.
	for _, checkErr := range []error{errors.New("authorization unavailable"), nil} {
		require.NoError(t, registry.Register(draftTestConnector{connectorType: f.ds.Type, contentError: checkErr}))
		require.ErrorIs(t, svc.ValidateConnection(ctx, f.ds.ID), checkErr)
		saved, err := svc.GetDataSource(ctx, f.ds.ID)
		require.NoError(t, err)
		require.Equal(t, types.DataSourceStatusPaused, saved.Status)
		require.Zero(t, f.scheduler.EntryCount())
	}
}

func testDraftValidatesCredentialsBeforeSyncScope(t *testing.T, connectorType string) {
	t.Helper()
	ctx := context.Background()
	denied := errors.New("document content access denied")
	connector := draftTestConnector{connectorType: connectorType, contentError: denied}
	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(connector))
	repo := &draftTestRepo{}
	service := &DataSourceService{
		dsRepo:            repo,
		kbService:         &processSyncKBService{kb: &types.KnowledgeBase{TenantID: 1}},
		connectorRegistry: registry,
	}
	credentials := map[string]interface{}{"secret": "secret"}
	config, err := (&types.DataSourceConfig{
		Type: connectorType, Credentials: credentials,
	}).ToJSON()
	require.NoError(t, err)
	draft := &types.DataSource{
		ID: "draft", TenantID: 1, KnowledgeBaseID: "kb", Type: connectorType,
		Status: types.DataSourceStatusPaused, Config: config,
	}

	require.NoError(t, service.ValidateCredentials(ctx, draft.Type, credentials))
	_, err = service.CreateDataSource(ctx, draft)
	require.NoError(t, err)

	active := *draft
	active.Status = types.DataSourceStatusActive
	_, err = service.UpdateDataSource(ctx, &active)
	require.ErrorIs(t, err, denied)
	require.Equal(t, types.DataSourceStatusPaused, repo.draft.Status)

	active.Config = nil
	active.Type = ""
	_, err = service.UpdateDataSource(ctx, &active)
	require.ErrorIs(t, err, denied)

	if connectorType == types.ConnectorTypeWecomDrive {
		require.NoError(t, service.ValidateConnection(ctx, draft.ID))
		require.ErrorIs(t, service.ResumeDataSource(ctx, draft.ID), denied)
		require.Equal(t, types.DataSourceStatusPaused, repo.draft.Status)
	}
}

type draftTestConnector struct {
	datasource.Connector
	connectorType   string
	contentError    error
	credentialError error
}

func (c draftTestConnector) Type() string { return c.connectorType }

func (c draftTestConnector) Validate(context.Context, *types.DataSourceConfig) error {
	return c.contentError
}

func (c draftTestConnector) ValidateCredentials(context.Context, *types.DataSourceConfig) error {
	return c.credentialError
}

type draftTestRepo struct {
	interfaces.DataSourceRepository
	draft *types.DataSource
}

func (r *draftTestRepo) Create(_ context.Context, draft *types.DataSource) error {
	r.draft = draft
	return nil
}

func (r *draftTestRepo) FindByID(context.Context, string) (*types.DataSource, error) {
	return r.draft, nil
}

func TestWecomDriveCredentialReplacement(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name                                     string
		newID                                    string
		cleared, reject, writeFailure, keepScope bool
	}{
		{name: "switch bot", newID: "new"},
		{name: "restore after clearing credentials", newID: "old", cleared: true},
		{name: "rotate secret", newID: " old ", keepScope: true},
		{name: "invalid credentials", newID: "new", reject: true, keepScope: true},
		{name: "failed write", newID: "new", writeFailure: true, keepScope: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSQLiteDataSourceDeleteFixture(t)
			f.ds.Type = types.ConnectorTypeWecomDrive
			cfg := types.DataSourceConfig{
				Type: f.ds.Type, Credentials: map[string]any{"bot_id": "old", "bot_secret": "previous"},
				ResourceIDs: []string{"space:old"},
				Settings:    map[string]any{"wecom_names": map[string]any{"space:old": "Old space"}, "other": "keep"},
			}
			blob, err := cfg.ToJSON()
			require.NoError(t, err)
			f.ds.Config = blob
			require.NoError(t, f.dsRepo.Update(ctx, f.ds))
			connector := draftTestConnector{connectorType: f.ds.Type}
			if tc.newID == "new" || tc.cleared {
				connector.contentError = errors.New("no new selection")
			}
			if tc.reject {
				connector.credentialError = errors.New("invalid credentials")
			}
			registry := datasource.NewConnectorRegistry()
			require.NoError(t, registry.Register(connector))
			svc := &DataSourceService{dsRepo: f.dsRepo, scheduler: f.scheduler, connectorRegistry: registry}
			if tc.cleared {
				require.NoError(t, svc.ClearDataSourceCredentials(ctx, f.ds.ID))
			}
			if tc.writeFailure {
				require.NoError(t, f.db.Exec(`CREATE TRIGGER reject_credentials BEFORE UPDATE ON data_sources
					BEGIN SELECT RAISE(FAIL, 'credential write failed'); END;`).Error)
			}
			next := map[string]any{"bot_id": tc.newID, "bot_secret": "replacement"}
			_, err = svc.UpdateDataSourceCredentials(ctx, f.ds.ID, next)
			switch {
			case tc.reject:
				require.ErrorIs(t, err, connector.credentialError)
			case tc.writeFailure:
				require.ErrorContains(t, err, "credential write failed")
			default:
				require.NoError(t, err)
				if !tc.keepScope {
					// Simulate a failed follow-up PUT and a secret rotation on the paused draft.
					_, err = svc.UpdateDataSource(ctx, &types.DataSource{
						ID: f.ds.ID, Status: types.DataSourceStatusActive,
					})
					require.ErrorIs(t, err, connector.contentError)
					next["bot_secret"] = "rotated"
					_, err = svc.UpdateDataSourceCredentials(ctx, f.ds.ID, next)
					require.NoError(t, err)
				}
			}
			saved, err := svc.GetDataSource(ctx, f.ds.ID)
			require.NoError(t, err)
			parsed, err := saved.ParseConfig()
			require.NoError(t, err)
			require.Equal(t, f.ds.SyncSchedule, saved.SyncSchedule)
			if tc.reject || tc.writeFailure {
				require.Equal(t, cfg.Credentials, parsed.Credentials)
			} else {
				require.Equal(t, next, parsed.Credentials)
			}
			if tc.keepScope {
				require.Equal(t, types.DataSourceStatusActive, saved.Status)
				require.Equal(t, 1, f.scheduler.EntryCount())
				require.Equal(t, cfg.ResourceIDs, parsed.ResourceIDs)
				require.Equal(t, cfg.Settings, parsed.Settings)
			} else {
				require.Equal(t, types.DataSourceStatusPaused, saved.Status)
				require.Zero(t, f.scheduler.EntryCount())
				require.Empty(t, parsed.ResourceIDs)
				require.Equal(t, map[string]any{"other": "keep"}, parsed.Settings)
			}
		})
	}
}

func TestProcessSyncCancelsWhenKnowledgeBaseDeleted(t *testing.T) {
	ds := &types.DataSource{
		ID:              "ds-1",
		TenantID:        1,
		KnowledgeBaseID: "kb-deleted",
		Type:            types.ConnectorTypeRSS,
		Status:          types.DataSourceStatusActive,
	}
	dsRepo := newKBDeleteDSRepo("kb-deleted", ds)
	syncLog := &types.SyncLog{
		ID:           "log-1",
		DataSourceID: ds.ID,
		TenantID:     ds.TenantID,
		Status:       types.SyncLogStatusRunning,
		StartedAt:    time.Now().UTC(),
	}
	syncLogRepo := &processSyncSyncLogRepo{logs: map[string]*types.SyncLog{syncLog.ID: syncLog}}

	svc := &DataSourceService{
		dsRepo:      dsRepo,
		syncLogRepo: syncLogRepo,
		kbService:   &processSyncKBService{getErr: apprepo.ErrKnowledgeBaseNotFound},
	}

	payload, err := json.Marshal(types.DataSourceSyncPayload{
		DataSourceID: ds.ID,
		TenantID:     ds.TenantID,
		SyncLogID:    syncLog.ID,
	})
	require.NoError(t, err)

	err = svc.ProcessSync(context.Background(), asynq.NewTask(types.TypeDataSourceSync, payload))
	require.NoError(t, err)

	updated := syncLogRepo.logs[syncLog.ID]
	require.NotNil(t, updated)
	assert.Equal(t, types.SyncLogStatusCanceled, updated.Status)
	assert.Equal(t, "knowledge base has been deleted", updated.ErrorMessage)
	require.NotNil(t, updated.FinishedAt)
}

type processSyncKBService struct {
	getErr error
	kb     *types.KnowledgeBase
}

func (s *processSyncKBService) CreateKnowledgeBase(context.Context, *types.KnowledgeBase) (*types.KnowledgeBase, error) {
	return nil, nil
}

func (s *processSyncKBService) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return s.kb, s.getErr
}

func (s *processSyncKBService) GetKnowledgeBaseByIDOnly(context.Context, string) (*types.KnowledgeBase, error) {
	return s.kb, s.getErr
}

func (s *processSyncKBService) GetKnowledgeBasesByIDsOnly(context.Context, []string) ([]*types.KnowledgeBase, error) {
	return nil, nil
}

func (s *processSyncKBService) FillKnowledgeBaseCounts(context.Context, *types.KnowledgeBase) error {
	return nil
}

func (s *processSyncKBService) ListKnowledgeBases(context.Context) ([]*types.KnowledgeBase, error) {
	return nil, nil
}

func (s *processSyncKBService) ListKnowledgeBasesByTenantID(context.Context, uint64) ([]*types.KnowledgeBase, error) {
	return nil, nil
}

func (s *processSyncKBService) UpdateKnowledgeBase(
	context.Context, string, string, string, *types.KnowledgeBaseConfig, *types.VLMConfig,
) (*types.KnowledgeBase, error) {
	return nil, nil
}
func (s *processSyncKBService) DeleteKnowledgeBase(context.Context, string) error { return nil }
func (s *processSyncKBService) TogglePinKnowledgeBase(context.Context, string) (*types.KnowledgeBase, error) {
	return nil, nil
}

func (s *processSyncKBService) HybridSearch(context.Context, string, types.SearchParams) ([]*types.SearchResult, error) {
	return nil, nil
}

func (s *processSyncKBService) HybridSearchWithRerank(
	ctx context.Context, id string, params types.SearchParams,
) (*types.RetrievalResult, error) {
	results, err := s.HybridSearch(ctx, id, params)
	return &types.RetrievalResult{Results: results}, err
}

func (s *processSyncKBService) ReadChunkImage(context.Context, *types.SearchResult) ([]byte, error) {
	return nil, nil
}

func (s *processSyncKBService) GetQueryEmbedding(context.Context, string, string) ([]float32, error) {
	return nil, nil
}

func (s *processSyncKBService) ResolveEmbeddingModelKeys(context.Context, []*types.KnowledgeBase) map[string]string {
	return nil
}

func (s *processSyncKBService) CopyKnowledgeBase(context.Context, string, string) (*types.KnowledgeBase, *types.KnowledgeBase, error) {
	return nil, nil, nil
}

func (s *processSyncKBService) DuplicateKnowledgeBase(context.Context, string) (*types.KnowledgeBase, error) {
	return nil, nil
}
func (s *processSyncKBService) GetRepository() interfaces.KnowledgeBaseRepository { return nil }
func (s *processSyncKBService) ProcessKBDelete(context.Context, *asynq.Task) error {
	return nil
}

var _ interfaces.KnowledgeBaseService = (*processSyncKBService)(nil)

type processSyncSyncLogRepo struct {
	logs map[string]*types.SyncLog
}

func (r *processSyncSyncLogRepo) Create(_ context.Context, log *types.SyncLog) error {
	r.logs[log.ID] = log
	return nil
}

func (r *processSyncSyncLogRepo) FindByID(_ context.Context, id string) (*types.SyncLog, error) {
	log, ok := r.logs[id]
	if !ok {
		return nil, errors.New("sync log not found")
	}
	return log, nil
}

func (r *processSyncSyncLogRepo) FindByDataSource(context.Context, string, int, int) ([]*types.SyncLog, error) {
	return nil, nil
}

func (r *processSyncSyncLogRepo) FindLatest(context.Context, string) (*types.SyncLog, error) {
	return nil, nil
}

func (r *processSyncSyncLogRepo) HasRunningSync(context.Context, string) (bool, error) {
	return false, nil
}

func (r *processSyncSyncLogRepo) Update(_ context.Context, log *types.SyncLog) error {
	r.logs[log.ID] = log
	return nil
}

func (r *processSyncSyncLogRepo) TouchRunningSync(context.Context, *types.SyncLog) (bool, error) {
	return true, nil
}

func (r *processSyncSyncLogRepo) FinishUnqueuedSync(
	ctx context.Context, log *types.SyncLog, _ *types.DataSource,
) error {
	return r.Update(ctx, log)
}

func (r *processSyncSyncLogRepo) UpdateResult(_ context.Context, log *types.SyncLog) error {
	return r.Update(context.Background(), log)
}

func (r *processSyncSyncLogRepo) CancelPendingByDataSource(context.Context, string) error {
	return nil
}
func (r *processSyncSyncLogRepo) CleanupOldLogs(context.Context, int) error { return nil }

func TestAllFetchedItemsFailedError(t *testing.T) {
	err := allFetchedItemsFailedError(&types.SyncResult{
		Total:  2,
		Failed: 2,
		Errors: []types.SyncItemError{{Message: "doc one: export failed"}},
	}, 0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "all fetched items failed during sync (2/2)")
	assert.Contains(t, err.Error(), "doc one: export failed")
}

func TestAllFetchedItemsFailedErrorIgnoresPartialFailure(t *testing.T) {
	err := allFetchedItemsFailedError(&types.SyncResult{
		Total:   3,
		Created: 1,
		Failed:  2,
	}, 0)
	require.NoError(t, err)
}

func TestAllFetchedItemsFailedErrorIgnoresSkippedItems(t *testing.T) {
	err := allFetchedItemsFailedError(&types.SyncResult{
		Total:   3,
		Skipped: 3,
	}, 0)
	require.NoError(t, err)
}

func TestAllFetchedItemsFailedErrorTruncatesLongDetail(t *testing.T) {
	err := allFetchedItemsFailedError(&types.SyncResult{
		Total:  1,
		Failed: 1,
		Errors: []types.SyncItemError{{Message: strings.Repeat("x", 600)}},
	}, 0)
	require.Error(t, err)
	assert.LessOrEqual(t, len(err.Error()), 560)
	assert.Contains(t, err.Error(), "...")
}

func TestAllFetchedItemsFailedErrorTruncatesChineseDetailAtRuneBoundary(t *testing.T) {
	// 499 ASCII bytes put byte 500 inside the first three-byte rune.
	message := strings.Repeat("x", 499) + strings.Repeat("导出失败", 50)
	err := allFetchedItemsFailedError(&types.SyncResult{
		Total:  1,
		Failed: 1,
		Errors: []types.SyncItemError{{Message: message}},
	}, 0)
	require.Error(t, err)
	assert.True(t, utf8.ValidString(err.Error()), "error message must be valid UTF-8")
	assert.LessOrEqual(t, len(err.Error()), 560)
	assert.True(t, strings.HasSuffix(err.Error(), strings.Repeat("x", 499)+"..."))
}

const deletedItemConnectorType = "test-sync-deletion"

type deletedItemConnector struct{}

func (deletedItemConnector) Type() string { return deletedItemConnectorType }
func (deletedItemConnector) Validate(context.Context, *types.DataSourceConfig) error {
	return nil
}

func (deletedItemConnector) ListResources(context.Context, *types.DataSourceConfig, string) ([]types.Resource, error) {
	return nil, nil
}

func (deletedItemConnector) ResolveResourceAncestors(
	context.Context, *types.DataSourceConfig, []string,
) ([]string, error) {
	return nil, nil
}

func (deletedItemConnector) FetchAll(context.Context, *types.DataSourceConfig, []string) ([]types.FetchedItem, error) {
	return []types.FetchedItem{{
		ExternalID:       "file:gone",
		SourceResourceID: "folder:1",
		IsDeleted:        true,
	}}, nil
}

func (deletedItemConnector) FetchIncremental(
	context.Context, *types.DataSourceConfig, *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	items, err := (deletedItemConnector{}).FetchAll(context.Background(), nil, nil)
	return items, nil, err
}

type processSyncTenantRepo struct {
	interfaces.TenantRepository
	tenant *types.Tenant
}

func (r *processSyncTenantRepo) GetTenantByID(context.Context, uint64) (*types.Tenant, error) {
	return r.tenant, nil
}

type processSyncTagService struct {
	interfaces.KnowledgeTagService
	ctx context.Context
}

func (s *processSyncTagService) FindOrCreateTagByName(
	ctx context.Context,
	_ string,
	_ string,
) (*types.KnowledgeTag, error) {
	s.ctx = ctx
	return nil, nil
}

type deletionLookupKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	knowledge         *types.Knowledge
	lookupErr         error
	metadataUpdates   []map[string]string // metadata persisted via UpdateKnowledge / UpdateKnowledgeColumn
	metadataUpdateErr error
	hardDeleted       []string
	hardDeleteErr     error
	tenantID          uint64
	knowledgeBaseID   string
	dataSourceID      string
	externalID        string
}

func (r *deletionLookupKnowledgeRepo) UpdateKnowledge(_ context.Context, knowledge *types.Knowledge) error {
	if r.metadataUpdateErr != nil {
		return r.metadataUpdateErr
	}
	metadata := map[string]string{}
	if len(knowledge.Metadata) > 0 {
		if err := json.Unmarshal(knowledge.Metadata, &metadata); err != nil {
			return err
		}
	}
	r.metadataUpdates = append(r.metadataUpdates, metadata)
	return nil
}

func (r *deletionLookupKnowledgeRepo) UpdateKnowledgeColumn(
	ctx context.Context, id string, column string, value interface{},
) error {
	if column != "metadata" {
		return fmt.Errorf("unexpected column update %q", column)
	}
	raw, ok := value.(types.JSON)
	if !ok {
		return fmt.Errorf("unexpected metadata value %T", value)
	}
	return r.UpdateKnowledge(ctx, &types.Knowledge{ID: id, Metadata: raw})
}

func (r *deletionLookupKnowledgeRepo) FindByDataSourceExternalID(
	_ context.Context, tenantID uint64, knowledgeBaseID, dataSourceID, externalID string,
) (*types.Knowledge, error) {
	if r.lookupErr != nil {
		return nil, r.lookupErr
	}
	r.tenantID = tenantID
	r.knowledgeBaseID = knowledgeBaseID
	r.dataSourceID = dataSourceID
	r.externalID = externalID
	return r.knowledge, nil
}

func (r *deletionLookupKnowledgeRepo) HardDeleteKnowledge(_ context.Context, _ uint64, id string) error {
	if r.hardDeleteErr != nil {
		return r.hardDeleteErr
	}
	r.hardDeleted = append(r.hardDeleted, id)
	return nil
}

func (r *deletionLookupKnowledgeRepo) HardDeleteKnowledgeList(_ context.Context, _ uint64, ids []string) error {
	for _, id := range ids {
		if err := r.HardDeleteKnowledge(context.Background(), 0, id); err != nil {
			return err
		}
	}
	return nil
}

// scopedDeletionRepo models two data sources sharing the same external_id.
type scopedDeletionRepo struct {
	interfaces.KnowledgeRepository
	live        map[string]*types.Knowledge
	hardDeleted []string
}

func (r *scopedDeletionRepo) FindByDataSourceExternalID(
	_ context.Context, _ uint64, _, dataSourceID, externalID string,
) (*types.Knowledge, error) {
	if r.live == nil {
		return nil, nil
	}
	return r.live[dataSourceID+"|"+externalID], nil
}

func (r *scopedDeletionRepo) HardDeleteKnowledge(_ context.Context, _ uint64, id string) error {
	r.hardDeleted = append(r.hardDeleted, id)
	return nil
}

func (r *scopedDeletionRepo) HardDeleteKnowledgeList(_ context.Context, _ uint64, ids []string) error {
	r.hardDeleted = append(r.hardDeleted, ids...)
	return nil
}

// keyedDeletionRepo maps external_id to live knowledge for multi-item sync tests.
type keyedDeletionRepo struct {
	interfaces.KnowledgeRepository
	items         map[string]*types.Knowledge
	hardDeleted   []string
	hardDeleteErr error
}

func (r *keyedDeletionRepo) FindByDataSourceExternalID(
	_ context.Context, _ uint64, _, _, externalID string,
) (*types.Knowledge, error) {
	if r.items == nil {
		return nil, nil
	}
	return r.items[externalID], nil
}

func (r *keyedDeletionRepo) HardDeleteKnowledge(_ context.Context, _ uint64, id string) error {
	if r.hardDeleteErr != nil {
		return r.hardDeleteErr
	}
	r.hardDeleted = append(r.hardDeleted, id)
	return nil
}

func (r *keyedDeletionRepo) HardDeleteKnowledgeList(_ context.Context, _ uint64, ids []string) error {
	for _, id := range ids {
		if err := r.HardDeleteKnowledge(context.Background(), 0, id); err != nil {
			return err
		}
	}
	return nil
}

// syncDeletionHarness wires a DataSourceService around a connector that always
// reports one deleted item, with overridable lookup/delete fakes.
type syncDeletionHarness struct {
	ds            *types.DataSource
	syncLogID     string
	syncLogRepo   *processSyncSyncLogRepo
	knowledgeRepo *deletionLookupKnowledgeRepo
	knowledgeSvc  *sweepFakeKS
	svc           *DataSourceService
}

// newSyncDeletionHarness builds a full-sync ProcessSync fixture. Passing nil
// for repo/ks selects the happy-path defaults: an existing knowledge item and
// no lookup/delete errors.
func newSyncDeletionHarness(
	t *testing.T, syncDeletions bool, dsID, logID string,
	repo *deletionLookupKnowledgeRepo, ks *sweepFakeKS,
) *syncDeletionHarness {
	t.Helper()
	configJSON, err := (&types.DataSourceConfig{Type: deletedItemConnectorType}).ToJSON()
	require.NoError(t, err)

	ds := &types.DataSource{
		ID:              dsID,
		TenantID:        1,
		KnowledgeBaseID: "kb-1",
		Name:            "Sync Deletion",
		Type:            deletedItemConnectorType,
		Config:          configJSON,
		SyncMode:        types.SyncModeFull,
		Status:          types.DataSourceStatusActive,
		SyncDeletions:   syncDeletions,
	}
	syncLog := &types.SyncLog{
		ID:           logID,
		DataSourceID: ds.ID,
		TenantID:     ds.TenantID,
		Status:       types.SyncLogStatusRunning,
		StartedAt:    time.Now().UTC(),
	}
	if repo == nil {
		repo = &deletionLookupKnowledgeRepo{knowledge: &types.Knowledge{ID: "knowledge-gone"}}
	}
	if ks == nil {
		ks = &sweepFakeKS{repo: repo}
	}
	syncLogRepo := &processSyncSyncLogRepo{logs: map[string]*types.SyncLog{syncLog.ID: syncLog}}
	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(deletedItemConnector{}))

	return &syncDeletionHarness{
		ds:            ds,
		syncLogID:     syncLog.ID,
		syncLogRepo:   syncLogRepo,
		knowledgeRepo: repo,
		knowledgeSvc:  ks,
		svc: &DataSourceService{
			dsRepo:            newKBDeleteDSRepo(ds.KnowledgeBaseID, ds),
			syncLogRepo:       syncLogRepo,
			knowledgeService:  ks,
			kbService:         &processSyncKBService{kb: &types.KnowledgeBase{ID: ds.KnowledgeBaseID, TenantID: ds.TenantID}},
			connectorRegistry: registry,
			tenantRepo:        &processSyncTenantRepo{tenant: &types.Tenant{ID: ds.TenantID}},
			tagService:        &processSyncTagService{},
		},
	}
}

// run executes a full sync and returns the persisted sync log plus the error
// ProcessSync returned (non-nil when every fetched item failed).
func (h *syncDeletionHarness) run(t *testing.T) (*types.SyncLog, error) {
	t.Helper()
	payload, err := json.Marshal(types.DataSourceSyncPayload{
		DataSourceID: h.ds.ID,
		TenantID:     h.ds.TenantID,
		SyncLogID:    h.syncLogID,
		ForceFull:    true,
	})
	require.NoError(t, err)
	err = h.svc.ProcessSync(context.Background(), asynq.NewTask(types.TypeDataSourceSync, payload))

	updated := h.syncLogRepo.logs[h.syncLogID]
	require.NotNil(t, updated)
	return updated, err
}

// deletionFailedCount extracts the SyncResult.deletion_failed counter without
// referencing the SyncResult type, so these tests stay independent of the
// field's commit.
func deletionFailedCount(t *testing.T, log *types.SyncLog) int {
	t.Helper()
	var counters struct {
		DeletionFailed int `json:"deletion_failed"`
	}
	require.NoError(t, json.Unmarshal(log.Result, &counters))
	return counters.DeletionFailed
}

// TestProcessSync_SyncDeletionsDeletesMatchingKnowledge verifies that a
// deleted source item removes the matching KB knowledge (counted as Deleted),
// and that the lookup is scoped to tenant, KB, data source and external ID.
// TestIngestItem_URLCreationAttachesDataSourceMetadata verifies that a
// URL-only item gets its datasource scoping keys attached right after
// creation, so a later source-side deletion can find it via
// FindByDataSourceExternalID (CreateKnowledgeFromURL itself persists no
// metadata).
func TestIngestItem_URLCreationAttachesDataSourceMetadata(t *testing.T) {
	ds := &types.DataSource{ID: "ds-1", TenantID: 1, KnowledgeBaseID: "kb-1"}
	repo := &deletionLookupKnowledgeRepo{}
	ks := &sweepFakeKS{repo: repo, createURLKnowledge: &types.Knowledge{ID: "url-knowledge-1"}}
	svc := &DataSourceService{knowledgeService: ks}

	isUpdate, err := svc.ingestItem(context.Background(), ds, &types.FetchedItem{
		ExternalID: "url:1",
		URL:        "https://example.com/doc",
	}, nil)
	require.NoError(t, err)
	assert.False(t, isUpdate)
	require.Len(t, repo.metadataUpdates, 1)
	assert.Equal(t, ds.ID, repo.metadataUpdates[0]["datasource_id"])
	assert.Equal(t, "url:1", repo.metadataUpdates[0]["external_id"])
}

// TestIngestItem_PersistsSourceUpdatedAt verifies that the connector-supplied
// last-modified time reaches the persisted metadata as an RFC3339 UTC string,
// and that an item without one gets no key rather than a zero time.
func TestIngestItem_PersistsSourceUpdatedAt(t *testing.T) {
	ds := &types.DataSource{ID: "ds-1", TenantID: 1, KnowledgeBaseID: "kb-1"}
	edited := time.Date(2023, 4, 5, 6, 7, 8, 0, time.FixedZone("CST", 8*3600))

	repo := &deletionLookupKnowledgeRepo{}
	ks := &sweepFakeKS{repo: repo, createURLKnowledge: &types.Knowledge{ID: "url-knowledge-1"}}
	svc := &DataSourceService{knowledgeService: ks}
	created := time.Date(2021, 1, 2, 3, 4, 5, 0, time.UTC)
	_, err := svc.ingestItem(context.Background(), ds, &types.FetchedItem{
		ExternalID: "url:1",
		URL:        "https://example.com/doc",
		UpdatedAt:  edited,
		CreatedAt:  created,
	}, nil)
	require.NoError(t, err)
	require.Len(t, repo.metadataUpdates, 1)
	assert.Equal(t, "2023-04-04T22:07:08Z", repo.metadataUpdates[0]["source_updated_at"])
	assert.Equal(t, "2021-01-02T03:04:05Z", repo.metadataUpdates[0]["source_created_at"])

	repo = &deletionLookupKnowledgeRepo{}
	ks = &sweepFakeKS{repo: repo, createURLKnowledge: &types.Knowledge{ID: "url-knowledge-2"}}
	svc = &DataSourceService{knowledgeService: ks}
	_, err = svc.ingestItem(context.Background(), ds, &types.FetchedItem{
		ExternalID: "url:2",
		URL:        "https://example.com/doc2",
	}, nil)
	require.NoError(t, err)
	require.Len(t, repo.metadataUpdates, 1)
	_, present := repo.metadataUpdates[0]["source_updated_at"]
	assert.False(t, present)
	_, present = repo.metadataUpdates[0]["source_created_at"]
	assert.False(t, present)
}

func TestProcessSync_SyncDeletionsDeletesMatchingKnowledge(t *testing.T) {
	h := newSyncDeletionHarness(t, true, "ds-delete-characterization", "log-delete-characterization", nil, nil)
	updated, err := h.run(t)
	require.NoError(t, err)

	assert.Equal(t, 1, updated.ItemsDeleted)
	assert.Equal(t, []string{"knowledge-gone"}, h.knowledgeSvc.deleted)
	assert.Equal(t, h.ds.TenantID, h.knowledgeRepo.tenantID)
	assert.Equal(t, h.ds.KnowledgeBaseID, h.knowledgeRepo.knowledgeBaseID)
	assert.Equal(t, h.ds.ID, h.knowledgeRepo.dataSourceID)
	assert.Equal(t, "file:gone", h.knowledgeRepo.externalID)
}

// TestProcessSync_SyncDeletionsDisabledSkipsDeletion verifies that with
// SyncDeletions off the item is neither deleted nor counted (Deleted=0,
// Skipped=0, no DeleteKnowledge call).
func TestProcessSync_SyncDeletionsDisabledSkipsDeletion(t *testing.T) {
	h := newSyncDeletionHarness(t, false, "ds-delete-disabled", "log-delete-disabled", nil, nil)
	updated, err := h.run(t)
	require.NoError(t, err)

	assert.Empty(t, h.knowledgeSvc.deleted)
	assert.Equal(t, 0, updated.ItemsDeleted)
	assert.Equal(t, 0, updated.ItemsSkipped)
}

// TestProcessSync_SyncDeletionsAlreadyGoneCountsSkipped verifies the
// idempotent path: the source item reports deletion but no KB knowledge
// matches, so the item counts as Skipped and nothing is deleted.
func TestProcessSync_SyncDeletionsAlreadyGoneCountsSkipped(t *testing.T) {
	h := newSyncDeletionHarness(t, true, "ds-delete-gone", "log-delete-gone", &deletionLookupKnowledgeRepo{}, nil)
	updated, err := h.run(t)
	require.NoError(t, err)

	assert.Empty(t, h.knowledgeSvc.deleted)
	assert.Equal(t, 0, updated.ItemsDeleted)
	assert.Equal(t, 1, updated.ItemsSkipped)
}

// TestProcessSync_SyncDeletionsLookupFailureCountsFailed verifies that a
// failing scoped lookup surfaces as a Failed item with the
// deletion_lookup_failed code, increments DeletionFailed, and never calls
// DeleteKnowledge.
func TestProcessSync_SyncDeletionsLookupFailureCountsFailed(t *testing.T) {
	repo := &deletionLookupKnowledgeRepo{lookupErr: errors.New("lookup failed")}
	h := newSyncDeletionHarness(t, true, "ds-delete-lookup-fail", "log-delete-lookup-fail", repo, nil)
	updated, err := h.run(t)
	require.Error(t, err)

	assert.Empty(t, h.knowledgeSvc.deleted)
	assert.Equal(t, 0, updated.ItemsDeleted)
	assert.Equal(t, 1, updated.ItemsFailed)
	result, err := updated.ParseResult()
	require.NoError(t, err)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "deletion_lookup_failed", result.Errors[0].Code)
	assert.Equal(t, 1, deletionFailedCount(t, updated))
}

// TestProcessSync_SyncDeletionsDeleteFailureCountsFailed verifies that a
// failing DeleteKnowledge call surfaces as a Failed item with the
// deletion_failed code and increments DeletionFailed without counting
// the item as Deleted.
func TestProcessSync_SyncDeletionsDeleteFailureCountsFailed(t *testing.T) {
	h := newSyncDeletionHarness(t, true, "ds-delete-fail", "log-delete-fail", nil, nil)
	h.knowledgeSvc.deleteErr = errors.New("delete failed")
	updated, err := h.run(t)
	require.Error(t, err)

	assert.Equal(t, []string{"knowledge-gone"}, h.knowledgeSvc.deleted)
	assert.Equal(t, 0, updated.ItemsDeleted)
	assert.Equal(t, 1, updated.ItemsFailed)
	result, err := updated.ParseResult()
	require.NoError(t, err)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "deletion_failed", result.Errors[0].Code)
	assert.Equal(t, 1, deletionFailedCount(t, updated))
}

func TestProcessSync_SyncDeletionsHardDeletesRow(t *testing.T) {
	h := newSyncDeletionHarness(t, true, "ds-delete-hard", "log-delete-hard", nil, nil)
	updated, err := h.run(t)
	require.NoError(t, err)

	assert.Equal(t, 1, updated.ItemsDeleted)
	assert.Equal(t, []string{"knowledge-gone"}, h.knowledgeSvc.deleted)
	assert.Equal(t, []string{"knowledge-gone"}, h.knowledgeRepo.hardDeleted)
}

func TestApplyFetchedItem_SyncDeletionScopedPerDataSource(t *testing.T) {
	repo := &scopedDeletionRepo{live: map[string]*types.Knowledge{
		"ds-a|file:shared": {ID: "knowledge-a"},
		"ds-b|file:shared": {ID: "knowledge-b"},
	}}
	ks := &sweepFakeKS{repo: repo}
	svc := &DataSourceService{knowledgeService: ks}

	result := &types.SyncResult{}
	dsA := &types.DataSource{
		ID: "ds-a", TenantID: 1, KnowledgeBaseID: "kb-1", SyncDeletions: true,
	}
	svc.applyFetchedItem(context.Background(), dsA, &types.FetchedItem{
		ExternalID: "file:shared",
		IsDeleted:  true,
	}, nil, result)

	assert.Equal(t, 1, result.Deleted)
	assert.Equal(t, []string{"knowledge-a"}, ks.deleted)
	assert.Equal(t, []string{"knowledge-a"}, repo.hardDeleted)
	assert.NotContains(t, ks.deleted, "knowledge-b")
}

type mixedSyncConnector struct{}

func (mixedSyncConnector) Type() string { return "test-sync-mixed" }
func (mixedSyncConnector) Validate(context.Context, *types.DataSourceConfig) error {
	return nil
}

func (mixedSyncConnector) ListResources(context.Context, *types.DataSourceConfig, string) ([]types.Resource, error) {
	return nil, nil
}

func (mixedSyncConnector) ResolveResourceAncestors(
	context.Context, *types.DataSourceConfig, []string,
) ([]string, error) {
	return nil, nil
}

func (mixedSyncConnector) FetchAll(context.Context, *types.DataSourceConfig, []string) ([]types.FetchedItem, error) {
	return []types.FetchedItem{
		{ExternalID: "file:gone", IsDeleted: true},
		{ExternalID: "file:new", Content: []byte("hello"), FileName: "new.txt"},
	}, nil
}

func (mixedSyncConnector) FetchIncremental(
	context.Context, *types.DataSourceConfig, *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	items, err := (mixedSyncConnector{}).FetchAll(context.Background(), nil, nil)
	return items, nil, err
}

func TestProcessSync_SyncDeletionsPartialWhenMixedResults(t *testing.T) {
	configJSON, err := (&types.DataSourceConfig{Type: "test-sync-mixed"}).ToJSON()
	require.NoError(t, err)

	ds := &types.DataSource{
		ID: "ds-mixed", TenantID: 1, KnowledgeBaseID: "kb-1",
		Type: "test-sync-mixed", Config: configJSON,
		SyncMode: types.SyncModeFull, Status: types.DataSourceStatusActive,
		SyncDeletions: true,
	}
	syncLog := &types.SyncLog{
		ID: "log-mixed", DataSourceID: ds.ID, TenantID: ds.TenantID,
		Status: types.SyncLogStatusRunning, StartedAt: time.Now().UTC(),
	}
	repo := &keyedDeletionRepo{
		items:         map[string]*types.Knowledge{"file:gone": {ID: "knowledge-gone"}},
		hardDeleteErr: errors.New("hard delete failed"),
	}
	ks := &sweepFakeKS{repo: repo}
	syncLogRepo := &processSyncSyncLogRepo{logs: map[string]*types.SyncLog{syncLog.ID: syncLog}}
	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(mixedSyncConnector{}))

	svc := &DataSourceService{
		dsRepo:            newKBDeleteDSRepo(ds.KnowledgeBaseID, ds),
		syncLogRepo:       syncLogRepo,
		knowledgeService:  ks,
		kbService:         &processSyncKBService{kb: &types.KnowledgeBase{ID: ds.KnowledgeBaseID, TenantID: ds.TenantID}},
		connectorRegistry: registry,
		tenantRepo:        &processSyncTenantRepo{tenant: &types.Tenant{ID: ds.TenantID}},
		tagService:        &processSyncTagService{},
	}

	payload, err := json.Marshal(types.DataSourceSyncPayload{
		DataSourceID: ds.ID, TenantID: ds.TenantID, SyncLogID: syncLog.ID, ForceFull: true,
	})
	require.NoError(t, err)
	err = svc.ProcessSync(context.Background(), asynq.NewTask(types.TypeDataSourceSync, payload))
	require.NoError(t, err, "partial failure must not fail the whole sync")

	updated := syncLogRepo.logs[syncLog.ID]
	require.NotNil(t, updated)
	assert.Equal(t, types.SyncLogStatusPartial, updated.Status)
	assert.Equal(t, 1, updated.ItemsFailed)
	assert.Equal(t, 1, updated.ItemsCreated)
	assert.Contains(t, updated.ErrorMessage, "deletion failure(s) will only retry on the next full sync")
}

func TestIngestItem_URLCreationMetadataAttachFailure(t *testing.T) {
	ds := &types.DataSource{ID: "ds-1", TenantID: 1, KnowledgeBaseID: "kb-1"}
	repo := &deletionLookupKnowledgeRepo{metadataUpdateErr: errors.New("db unavailable")}
	ks := &sweepFakeKS{repo: repo, createURLKnowledge: &types.Knowledge{ID: "url-knowledge-1"}}
	svc := &DataSourceService{knowledgeService: ks}

	_, err := svc.ingestItem(context.Background(), ds, &types.FetchedItem{
		ExternalID: "url:1",
		URL:        "https://example.com/doc",
	}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "attach datasource metadata")
}

type throttledDrive struct {
	draftTestConnector
	startCursors []*types.SyncCursor
}

func (c *throttledDrive) FetchStream(
	ctx context.Context, _ *types.DataSourceConfig, cursor *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	c.startCursors = append(c.startCursors, cursor)
	if cursor != nil {
		return cursor, c.contentError
	}
	if err := h.Checkpoint(ctx, &types.SyncCursor{ConnectorCursor: map[string]any{"file:1": "accepted"}}); err != nil {
		return nil, err
	}
	return nil, c.contentError
}

func TestWecomDriveRateLimitKeepsScheduleAndCheckpoint(t *testing.T) {
	for _, status := range []string{types.DataSourceStatusActive, types.DataSourceStatusPaused} {
		t.Run(status, func(t *testing.T) {
			svc, ds, _, log := newResyncHarness(t, nil, &resyncStreamConnector{})
			ds.Type, ds.Status = types.ConnectorTypeWecomDrive, status
			cfg := &types.DataSourceConfig{Type: ds.Type, ResourceIDs: []string{"space:team"}}
			var err error
			ds.Config, err = cfg.ToJSON()
			require.NoError(t, err)
			c := &throttledDrive{draftTestConnector: draftTestConnector{
				connectorType: ds.Type, contentError: fmt.Errorf("list: %w", datasource.ErrRateLimited),
			}}
			require.NoError(t, svc.connectorRegistry.Register(c))
			repo := &recordingDSRepo{kbDeleteDSRepo: *newKBDeleteDSRepo(ds.KnowledgeBaseID, ds)}
			svc.dsRepo = repo
			require.ErrorIs(t, svc.ValidateConnection(t.Context(), ds.ID), datasource.ErrRateLimited)
			require.Equal(t, status, ds.Status)

			payload, err := json.Marshal(types.DataSourceSyncPayload{
				DataSourceID: ds.ID, TenantID: ds.TenantID, SyncLogID: log.ID,
			})
			require.NoError(t, err)
			task := asynq.NewTask(types.TypeDataSourceSync, payload)
			ds.SyncMode = types.SyncModeFull
			// The initial attempt was throttled before any checkpoint. Only
			// the previous sync's completed cursor is available on redelivery.
			ds.LastSyncCursor, err = (&types.SyncCursor{
				LastSyncTime: log.StartedAt.Add(-time.Hour), ConnectorCursor: map[string]any{"file:1": "old"},
			}).ToJSON()
			require.NoError(t, err)
			err = svc.ProcessSync(types.WithTaskRetryMetadata(t.Context(), 1, 2), task)
			require.ErrorIs(t, err, datasource.ErrRateLimited)
			require.Equal(t, types.SyncLogStatusRunning, log.Status)
			require.Nil(t, log.FinishedAt)
			require.Len(t, repo.updated, 1)

			// A full sync in Lite must resume its own checkpoint on redelivery.
			log.ItemsCreated, log.ItemsFailed = 1, 1
			err = svc.ProcessSync(types.WithTaskRetryMetadata(t.Context(), 2, 2), task)
			require.ErrorIs(t, err, datasource.ErrRateLimited)
			require.Len(t, c.startCursors, 2)
			require.Nil(t, c.startCursors[0])
			require.NotNil(t, c.startCursors[1])
			require.Equal(t, "accepted", c.startCursors[1].ConnectorCursor["file:1"])
			require.Equal(t, types.SyncLogStatusFailed, log.Status)
			require.NotNil(t, log.FinishedAt)
			require.Equal(t, 1, log.ItemsCreated)
			require.Equal(t, 1, log.ItemsTotal)
			require.Zero(t, log.ItemsFailed)
			require.Len(t, repo.updated, 2)
			saved := repo.updated[1]
			require.Equal(t, status, saved.Status)
			require.Nil(t, saved.LastSyncAt)
			cursor, err := saved.ParseSyncCursor()
			require.NoError(t, err)
			require.Equal(t, "accepted", cursor.ConnectorCursor["file:1"])
		})
	}
}

func TestSharePointDataSourceDraftAndCredentials(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("k", 32))
	ctx := context.Background()
	denied := errors.New("must choose resources")
	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(draftTestConnector{
		connectorType: types.ConnectorTypeSharePoint, contentError: denied,
	}))
	repo := &draftTestRepo{}
	svc := &DataSourceService{
		dsRepo: repo, connectorRegistry: registry,
		kbService: &processSyncKBService{kb: &types.KnowledgeBase{TenantID: 1}},
	}
	draft := &types.DataSource{
		ID: "draft", TenantID: 1, KnowledgeBaseID: "kb", Type: types.ConnectorTypeSharePoint,
		Status: types.DataSourceStatusPaused, SyncDeletions: true, LastSyncCursor: types.JSON(`{"forged":true}`),
		Config: types.JSON(`{"credentials":{"client_secret":"never-store-as-plaintext",
"site_url":"https://demo.sharepoint.com"}}`),
	}
	_, err := svc.CreateDataSource(ctx, draft)
	require.NoError(t, err)
	require.NotContains(t, string(repo.draft.Config), "never-store-as-plaintext")
	require.Empty(t, repo.draft.LastSyncCursor)
	require.False(t, repo.draft.SyncDeletions)
	cfg, err := repo.draft.ParseConfig()
	require.NoError(t, err)
	require.Equal(t, "never-store-as-plaintext", cfg.Credentials["client_secret"])
	active := *draft
	active.Status = types.DataSourceStatusActive
	active.Config = nil
	_, err = svc.UpdateDataSource(ctx, &active)
	require.ErrorIs(t, err, denied)
	_, err = svc.UpdateDataSourceCredentials(ctx, draft.ID,
		map[string]any{"site_url": "https://different.sharepoint.com"})
	require.ErrorIs(t, err, datasource.ErrInvalidConfig)
}

func TestSharePointDeletionSettings(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("k", 32))
	ctx := context.Background()
	f := newSQLiteDataSourceDeleteFixture(t)
	ds := f.ds
	ds.Type = types.ConnectorTypeSharePoint
	ds.Status = types.DataSourceStatusPaused
	ds.SyncMode = types.SyncModeIncremental
	ds.SyncDeletions = false
	ds.Config = types.JSON(`{"type":"sharepoint","resource_ids":["d"]}`)
	require.NoError(t, f.dsRepo.Update(ctx, ds))
	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(draftTestConnector{connectorType: types.ConnectorTypeSharePoint}))
	svc := &DataSourceService{dsRepo: f.dsRepo, scheduler: f.scheduler, connectorRegistry: registry}
	before, err := f.dsRepo.FindByID(ctx, ds.ID)
	require.NoError(t, err)
	patch := func(on bool) string {
		after := *before
		after.SyncDeletions = on
		before, err = svc.PatchDataSourceSyncSettings(ctx, before, &after, []string{"sync_deletions"})
		require.NoError(t, err)
		require.Equal(t, on, before.SyncDeletions)
		cfg, err := before.ParseConfig()
		require.NoError(t, err)
		return cfg.SharePointDeletionEpoch
	}
	epoch := patch(true)
	require.NotEmpty(t, epoch)
	require.Equal(t, epoch, patch(true))
	running := *before
	repo := &deletionLookupKnowledgeRepo{knowledge: &types.Knowledge{ID: "imported"}, lookupErr: errors.New("db unavailable")}
	ks := &sweepFakeKS{repo: repo}
	svc.knowledgeService = ks
	item := types.FetchedItem{ExternalID: "file-key", IsDeleted: true, RetryOnFailure: true}
	failed := &streamSyncHandler{svc: svc, ds: &running, result: &types.SyncResult{}}
	require.Error(t, failed.Emit(ctx, item))
	require.Equal(t, 1, failed.result.DeletionFailed)
	require.Empty(t, ks.deleted)
	repo.lookupErr = nil
	retry := &streamSyncHandler{svc: svc, ds: &running, result: &types.SyncResult{}}
	require.NoError(t, retry.Emit(ctx, item))
	require.Equal(t, []string{"imported"}, ks.deleted)
	require.Equal(t, []string{"imported"}, repo.hardDeleted)
	require.Equal(t, ds.ID, repo.dataSourceID)
	require.Equal(t, item.ExternalID, repo.externalID)
	require.Empty(t, patch(false))
	require.ErrorIs(t, retry.Emit(ctx, item), datasource.ErrSyncCanceled)
	require.NotEqual(t, epoch, patch(true))
	require.ErrorIs(t, retry.Emit(ctx, item), datasource.ErrSyncCanceled)
	require.Len(t, ks.deleted, 1)
	full := *before
	full.SyncMode = types.SyncModeFull
	saved, err := svc.PatchDataSourceSyncSettings(ctx, before, &full, []string{"sync_mode"})
	require.NoError(t, err)
	require.False(t, saved.SyncDeletions)
	folder := *saved
	folder.SyncDeletions = true
	folder.SyncMode = types.SyncModeIncremental
	folder.Config = types.JSON(`{"resource_ids":["d:folder"],"sharepoint_deletion_epoch":"forged"}`)
	_, err = svc.UpdateDataSource(ctx, &folder)
	require.NoError(t, err)
	current, err := f.dsRepo.FindSyncConfig(ctx, ds.ID)
	require.NoError(t, err)
	require.False(t, current.SyncDeletions)
	require.NotContains(t, string(current.Config), "forged")
}

func TestSharePointPausedDraftUpdateWithoutStatusValidatesCredentialsOnly(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("k", 32))
	fixture := newSQLiteDataSourceDeleteFixture(t)
	ctx := context.Background()

	cfg := types.DataSourceConfig{
		Type:        types.ConnectorTypeSharePoint,
		Credentials: map[string]any{"site_url": "https://demo.sharepoint.com"},
	}
	blob, err := cfg.ToJSON()
	require.NoError(t, err)
	fixture.ds.Type = types.ConnectorTypeSharePoint
	fixture.ds.Status = types.DataSourceStatusPaused
	fixture.ds.SyncSchedule = ""
	fixture.ds.Config = blob
	require.NoError(t, fixture.dsRepo.Update(ctx, fixture.ds))

	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(draftTestConnector{
		connectorType: types.ConnectorTypeSharePoint,
		contentError:  errors.New("full validation must not run for a paused draft"),
	}))
	svc := &DataSourceService{
		dsRepo: fixture.dsRepo, syncLogRepo: fixture.syncLogRepo, scheduler: fixture.scheduler,
		kbService: &processSyncKBService{kb: &types.KnowledgeBase{TenantID: 1}}, connectorRegistry: registry,
	}

	// The resource picker flush (ensureTempDataSource) omits status while the
	// sync scope is still being chosen: it must stay a paused draft and run
	// credentials-only validation instead of rejecting the empty selection.
	update := &types.DataSource{
		ID: fixture.ds.ID, Type: types.ConnectorTypeSharePoint,
		Config: types.JSON(`{"credentials":{"site_url":"https://demo.sharepoint.com"},
"settings":{"include_extensions":"pdf"}}`),
		SyncSchedule: "0 0 */6 * * *",
	}
	_, err = svc.UpdateDataSource(ctx, update)
	require.NoError(t, err)
	stored, err := fixture.dsRepo.FindByID(ctx, fixture.ds.ID)
	require.NoError(t, err)
	require.Equal(t, types.DataSourceStatusPaused, stored.Status)

	// Explicitly activating the draft still runs full validation and fails
	// while no resources are selected.
	activate := *update
	activate.Status = types.DataSourceStatusActive
	_, err = svc.UpdateDataSource(ctx, &activate)
	require.ErrorContains(t, err, "full validation must not run for a paused draft")
}

func (r *processSyncSyncLogRepo) TryStartSync(ctx context.Context, log *types.SyncLog) error {
	return r.Create(ctx, log)
}

func TestDataSourceRSSBindsHeadersToFeedOrigins(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, urls string
		keep       bool
	}{
		{"same origin", "https://feeds.example/second", true},
		{"explicit default port", "https://FEEDS.example:443/second", true},
		{"remove a feed", "https://feeds.example/items", true},
		{"new origin", "https://new.example/items", false},
		{"add another origin", "https://feeds.example/items,https://new.example/rss", false},
		{"change port", "https://feeds.example:8443/items", false},
		{"change scheme", "http://feeds.example/items", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSQLiteDataSourceDeleteFixture(t)
			registry := datasource.NewConnectorRegistry()
			require.NoError(t, registry.Register(draftTestConnector{connectorType: types.ConnectorTypeRSS}))
			svc := &DataSourceService{dsRepo: f.dsRepo, scheduler: f.scheduler, connectorRegistry: registry}
			config := &types.DataSourceConfig{
				Type:        types.ConnectorTypeRSS,
				Settings:    map[string]any{"feed_urls": "https://feeds.example/items, https://existing.example/rss"},
				Credentials: map[string]any{"auth_headers": "X-Test: stored"},
			}
			var err error
			f.ds.Type = types.ConnectorTypeRSS
			f.ds.Config, err = config.ToJSON()
			require.NoError(t, err)
			require.NoError(t, f.dsRepo.Update(ctx, f.ds))
			update := *f.ds
			update.Type = "" // a partial edit inherits the stored connector
			config.Settings["feed_urls"] = tc.urls
			config.Credentials = nil
			update.Config, err = config.ToJSON()
			require.NoError(t, err)
			_, err = svc.UpdateDataSource(ctx, &update)
			require.NoError(t, err)
			stored, err := f.dsRepo.FindByID(ctx, update.ID)
			require.NoError(t, err)
			got, err := stored.ParseConfig()
			require.NoError(t, err)
			require.Equal(t, tc.urls, got.Settings["feed_urls"])
			require.Equal(t, tc.keep, got.HasConfiguredCredentials(types.ConnectorTypeRSS))
		})
	}
}
