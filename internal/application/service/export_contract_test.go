package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/requirementimpact"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// contractStreamConnector is a streaming connector that also hosts an export
// contract. It records the start cursor (nil = full pass) and the contract the
// sync run put on the context, so tests can assert both the force-full upgrade
// and that ingestion sees the fetched declaration rather than the embedded one.
type contractStreamConnector struct {
	resyncStreamConnector
	content  []byte
	revision string
	fetchErr error
	seenCtx  []context.Context
}

func (c *contractStreamConnector) Type() string { return types.ConnectorTypeGitLab }

func (c *contractStreamConnector) FetchContract(
	context.Context, *types.DataSourceConfig,
) ([]byte, string, error) {
	return c.content, c.revision, c.fetchErr
}

func (c *contractStreamConnector) FetchStream(
	ctx context.Context, cfg *types.DataSourceConfig, cursor *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	c.seenCtx = append(c.seenCtx, ctx)
	return c.resyncStreamConnector.FetchStream(ctx, cfg, cursor, h)
}

const testContractXML = `<ExcelConfig><files><file path="E:\a\B_测试.xlsx"><sheets>` +
	`<sheet sheet_name="测试" json_file_name="DictTest"><columns>` +
	`<column colunm_excel_name="编号" column_json_name="remote_id" column_json_type="number"/>` +
	`</columns></sheet></sheets></file></files></ExcelConfig>`

// newContractHarness wires a GitLab-typed data source around contractStreamConnector.
func newContractHarness(
	t *testing.T, storedRevision string, conn *contractStreamConnector,
) (*DataSourceService, *types.DataSource, *resyncDSRepo, *types.SyncLog) {
	t.Helper()
	settings := map[string]interface{}{
		"projects": []interface{}{map[string]interface{}{"project_id": "1457"}},
		"export_contract": map[string]interface{}{
			"project_id": "1460", "path": "tools/导表工具/工具配置/xx.xml",
		},
	}
	if storedRevision != "" {
		settings["export_contract_revision"] = storedRevision
	}
	cfg := &types.DataSourceConfig{
		Type:        types.ConnectorTypeGitLab,
		Credentials: map[string]interface{}{"base_url": "https://git.example.com", "access_token": "t"},
		Settings:    settings,
	}
	configJSON, err := cfg.ToJSON()
	require.NoError(t, err)
	ds := &types.DataSource{
		ID: "ds-contract", TenantID: 1, KnowledgeBaseID: "kb-1",
		Name: "GitLab Contract", Type: types.ConnectorTypeGitLab,
		Config: configJSON, SyncMode: types.SyncModeIncremental, Status: types.DataSourceStatusActive,
	}
	syncLog := &types.SyncLog{
		ID: "log-contract", DataSourceID: ds.ID, TenantID: ds.TenantID,
		Status: types.SyncLogStatusRunning, StartedAt: time.Now().UTC(),
	}
	dsRepo := &resyncDSRepo{kbDeleteDSRepo: *newKBDeleteDSRepo(ds.KnowledgeBaseID, ds)}
	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(conn))
	svc := &DataSourceService{
		dsRepo:            dsRepo,
		syncLogRepo:       &processSyncSyncLogRepo{logs: map[string]*types.SyncLog{syncLog.ID: syncLog}},
		kbService:         &processSyncKBService{kb: &types.KnowledgeBase{ID: ds.KnowledgeBaseID, TenantID: ds.TenantID}},
		connectorRegistry: registry,
		tenantRepo:        &processSyncTenantRepo{tenant: &types.Tenant{ID: ds.TenantID}},
		tagService:        &processSyncTagService{},
	}
	return svc, ds, dsRepo, syncLog
}

// A changed contract revision must upgrade the incremental sync to a full pass,
// publish the fetched declaration to ingestion via context, and persist the new
// revision only after success (UpdateSyncState never writes config, so the
// commit goes through its own PatchSyncSettings write).
func TestProcessSync_ContractChangeForcesFullAndPersistsRevision(t *testing.T) {
	conn := &contractStreamConnector{content: []byte(testContractXML), revision: "sha-new"}
	svc, ds, dsRepo, syncLog := newContractHarness(t, "sha-old", conn)
	ds.LastSyncCursor = makeConnectorCursor(t, map[string]map[string]string{"p": {"f": "1"}})

	log := runResyncSync(t, svc, ds, syncLog)
	assert.Equal(t, types.SyncLogStatusSuccess, log.Status)

	require.Len(t, conn.startCursors, 1)
	assert.Nil(t, conn.startCursors[0], "contract change must force a full pass")

	// Ingestion saw the fetched contract, not the embedded one.
	require.Len(t, conn.seenCtx, 1)
	contract, ok := requirementimpact.ContractFromContext(conn.seenCtx[0])
	require.True(t, ok)
	decl := contract.Workbook("B_测试.xlsx")
	require.Len(t, decl, 1)
	require.Equal(t, "remote_id", decl[0].Columns[0].Name)
	rev, ok := requirementimpact.ContractRevisionFromContext(conn.seenCtx[0])
	require.True(t, ok)
	assert.Equal(t, "sha-new", rev)

	// Revision persisted exactly once, via the guarded config patch.
	require.Equal(t, 1, dsRepo.updates)
	assert.Equal(t, "sha-new", settingsOf(t, dsRepo.configs[0])["export_contract_revision"])
	assert.Equal(t, "sha-new", ds.ExportContractRevision())
}

// Same revision as last success: the sync stays incremental and writes no config.
func TestProcessSync_ContractUnchangedStaysIncremental(t *testing.T) {
	conn := &contractStreamConnector{content: []byte(testContractXML), revision: "sha-same"}
	svc, ds, dsRepo, syncLog := newContractHarness(t, "sha-same", conn)
	ds.LastSyncCursor = makeConnectorCursor(t, map[string]map[string]string{"p": {"f": "1"}})

	log := runResyncSync(t, svc, ds, syncLog)
	assert.Equal(t, types.SyncLogStatusSuccess, log.Status)
	require.Len(t, conn.startCursors, 1)
	assert.NotNil(t, conn.startCursors[0], "unchanged contract must keep the sync incremental")
	assert.Equal(t, 0, dsRepo.updates)
}

// A failed run must not persist the new revision: the retry has to re-detect the
// change and force the full pass again.
func TestProcessSync_FailedRunKeepsOldContractRevision(t *testing.T) {
	conn := &contractStreamConnector{content: []byte(testContractXML), revision: "sha-new"}
	conn.failFetch = true
	svc, ds, dsRepo, syncLog := newContractHarness(t, "sha-old", conn)

	payload, err := json.Marshal(types.DataSourceSyncPayload{
		DataSourceID: ds.ID, TenantID: ds.TenantID, SyncLogID: syncLog.ID,
	})
	require.NoError(t, err)
	assert.Error(t, svc.ProcessSync(context.Background(), asynq.NewTask(types.TypeDataSourceSync, payload)))
	assert.Equal(t, 0, dsRepo.updates)
	assert.Equal(t, "sha-old", ds.ExportContractRevision())
}

// Remote fetch failure degrades to the embedded contract without failing the
// sync and without recording a revision (a transient outage is not a change).
func TestProcessSync_ContractFetchFailureFallsBackToEmbedded(t *testing.T) {
	conn := &contractStreamConnector{fetchErr: errors.New("gitlab unreachable")}
	svc, ds, dsRepo, syncLog := newContractHarness(t, "", conn)

	log := runResyncSync(t, svc, ds, syncLog)
	assert.Equal(t, types.SyncLogStatusSuccess, log.Status)
	require.Len(t, conn.seenCtx, 1)
	contract, ok := requirementimpact.ContractFromContext(conn.seenCtx[0])
	require.True(t, ok)
	embedded, err := requirementimpact.DefaultExportContract()
	require.NoError(t, err)
	assert.Equal(t, embedded.Revision, contract.Revision)
	_, hasRev := requirementimpact.ContractRevisionFromContext(conn.seenCtx[0])
	assert.False(t, hasRev, "fallback must not record a source revision")
	assert.Equal(t, 0, dsRepo.updates)
	assert.Empty(t, ds.ExportContractRevision())
}
