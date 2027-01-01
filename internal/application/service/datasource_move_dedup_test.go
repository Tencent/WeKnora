package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Regression tests for Tencent/WeKnora#6863:
// Moving a file to a new path/external_id without changing its content causes a
// connector to emit the new path first and the old path's IsDeleted tombstone
// later in the same sync run. When the channel uses KB-wide content-hash
// deduplication, the new path hits DuplicateKnowledgeError against the old row
// (skipped=1) and the subsequent deletion hard-deletes the old row (deleted=1),
// permanently losing the document while the connector cursor records the new
// path as synced.

type moveDedupKnowledgeService struct {
	*knowledgeService
	deletedIDs []string
}

func (s *moveDedupKnowledgeService) DeleteKnowledge(ctx context.Context, id string) error {
	s.deletedIDs = append(s.deletedIDs, id)
	return s.repo.DeleteKnowledge(ctx, 1, id)
}

type moveDedupStreamingConnector struct {
	connectorType string
	items         []types.FetchedItem
}

func (c *moveDedupStreamingConnector) Type() string { return c.connectorType }
func (c *moveDedupStreamingConnector) Validate(context.Context, *types.DataSourceConfig) error {
	return nil
}
func (c *moveDedupStreamingConnector) ListResources(
	context.Context, *types.DataSourceConfig, string,
) ([]types.Resource, error) {
	return nil, nil
}
func (c *moveDedupStreamingConnector) ResolveResourceAncestors(
	context.Context, *types.DataSourceConfig, []string,
) ([]string, error) {
	return nil, nil
}
func (c *moveDedupStreamingConnector) FetchAll(
	context.Context, *types.DataSourceConfig, []string,
) ([]types.FetchedItem, error) {
	return c.items, nil
}
func (c *moveDedupStreamingConnector) FetchIncremental(
	context.Context, *types.DataSourceConfig, *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	return c.items, &types.SyncCursor{LastSyncTime: time.Now().UTC()}, nil
}
func (c *moveDedupStreamingConnector) FetchStream(
	ctx context.Context, _ *types.DataSourceConfig, _ *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	for _, item := range c.items {
		if err := h.Emit(ctx, item); err != nil {
			return nil, err
		}
	}
	return &types.SyncCursor{LastSyncTime: time.Now().UTC()}, nil
}

type moveDedupBatchConnector struct {
	connectorType string
	items         []types.FetchedItem
}

func (c *moveDedupBatchConnector) Type() string { return c.connectorType }
func (c *moveDedupBatchConnector) Validate(context.Context, *types.DataSourceConfig) error {
	return nil
}
func (c *moveDedupBatchConnector) ListResources(
	context.Context, *types.DataSourceConfig, string,
) ([]types.Resource, error) {
	return nil, nil
}
func (c *moveDedupBatchConnector) ResolveResourceAncestors(
	context.Context, *types.DataSourceConfig, []string,
) ([]string, error) {
	return nil, nil
}
func (c *moveDedupBatchConnector) FetchAll(
	context.Context, *types.DataSourceConfig, []string,
) ([]types.FetchedItem, error) {
	return c.items, nil
}
func (c *moveDedupBatchConnector) FetchIncremental(
	context.Context, *types.DataSourceConfig, *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	return c.items, &types.SyncCursor{LastSyncTime: time.Now().UTC()}, nil
}

type moveDedupHarness struct {
	svc  *DataSourceService
	ds   *types.DataSource
	repo interfaces.KnowledgeRepository
	ks   *moveDedupKnowledgeService
	logs map[string]*types.SyncLog
}

func newMoveDedupHarness(
	t *testing.T, connector datasource.Connector, syncDeletions bool,
) *moveDedupHarness {
	t.Helper()
	db := setupKnowledgeSharedAccessDB(t)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	repo := &gitLabKnowledgeRepo{KnowledgeRepository: repository.NewKnowledgeRepository(db)}
	baseKS := &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1"}},
		fileSvc:   &createKnowledgeFileServiceStub{},
		task:      &createKnowledgeTaskEnqueuerStub{},
	}
	ks := &moveDedupKnowledgeService{knowledgeService: baseKS}

	configJSON, err := (&types.DataSourceConfig{Type: connector.Type()}).ToJSON()
	require.NoError(t, err)
	ds := &types.DataSource{
		ID:              "ds-move-1",
		TenantID:        1,
		KnowledgeBaseID: "kb-1",
		Name:            "Move Test",
		Type:            connector.Type(),
		Config:          configJSON,
		SyncMode:        types.SyncModeIncremental,
		Status:          types.DataSourceStatusActive,
		SyncDeletions:   syncDeletions,
	}
	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(connector))

	logs := map[string]*types.SyncLog{}
	svc := &DataSourceService{
		dsRepo:            newKBDeleteDSRepo(ds.KnowledgeBaseID, ds),
		syncLogRepo:       &processSyncSyncLogRepo{logs: logs},
		knowledgeService:  ks,
		kbService:         &processSyncKBService{kb: &types.KnowledgeBase{ID: ds.KnowledgeBaseID, TenantID: ds.TenantID}},
		connectorRegistry: registry,
		tenantRepo:        &processSyncTenantRepo{tenant: &types.Tenant{ID: ds.TenantID}},
		tagService:        &processSyncTagService{},
	}
	return &moveDedupHarness{svc: svc, ds: ds, repo: repo, ks: ks, logs: logs}
}

func (h *moveDedupHarness) runSync(t *testing.T, logID string) *types.SyncLog {
	t.Helper()
	syncLog := &types.SyncLog{
		ID:           logID,
		DataSourceID: h.ds.ID,
		TenantID:     h.ds.TenantID,
		Status:       types.SyncLogStatusRunning,
		StartedAt:    time.Now().UTC(),
	}
	h.logs[logID] = syncLog
	payload, err := json.Marshal(types.DataSourceSyncPayload{
		DataSourceID: h.ds.ID,
		TenantID:     h.ds.TenantID,
		SyncLogID:    logID,
	})
	require.NoError(t, err)
	require.NoError(t, h.svc.ProcessSync(context.Background(), asynq.NewTask(types.TypeDataSourceSync, payload)))
	return h.logs[logID]
}

func TestProcessSync_MovedFileSameContentPreservedInStreamingSync(t *testing.T) {
	conn := &moveDedupStreamingConnector{
		connectorType: "local_dir",
		items: []types.FetchedItem{{
			ExternalID:       "A.txt",
			Title:            "A.txt",
			FileName:         "A.txt",
			Content:          []byte("identical document content"),
			SourceResourceID: "root",
		}},
	}
	h := newMoveDedupHarness(t, conn, true)

	// Sync 1: initial import of A.txt.
	log1 := h.runSync(t, "log-1")
	require.Equal(t, types.SyncLogStatusSuccess, log1.Status)
	require.Equal(t, 1, log1.ItemsCreated)

	orig, err := h.repo.FindByDataSourceExternalID(context.Background(), 1, "kb-1", h.ds.ID, "A.txt")
	require.NoError(t, err)
	require.NotNil(t, orig)

	// Sync 2: A.txt moved to sub/B.txt (content unchanged). Connector emits the
	// new path first and the old path's deletion tombstone afterwards.
	conn.items = []types.FetchedItem{
		{
			ExternalID:       "sub/B.txt",
			Title:            "B.txt",
			FileName:         "sub/B.txt",
			Content:          []byte("identical document content"),
			SourceResourceID: "root/sub",
		},
		{
			ExternalID:       "A.txt",
			Title:            "A.txt",
			IsDeleted:        true,
			SourceResourceID: "root",
		},
	}
	log2 := h.runSync(t, "log-2")
	require.Equal(t, types.SyncLogStatusSuccess, log2.Status)
	assert.Equal(t, 0, log2.ItemsDeleted, "moved file must not be deleted")
	assert.Equal(t, 0, log2.ItemsSkipped, "moved file must not remain skipped")
	assert.Equal(t, 1, log2.ItemsUpdated, "moved file should be re-keyed in place as updated")
	assert.Empty(t, h.ks.deletedIDs, "original knowledge row should be re-keyed rather than deleted")

	oldRow, err := h.repo.FindByDataSourceExternalID(context.Background(), 1, "kb-1", h.ds.ID, "A.txt")
	require.NoError(t, err)
	assert.Nil(t, oldRow, "old external_id must no longer resolve")

	movedRow, err := h.repo.FindByDataSourceExternalID(context.Background(), 1, "kb-1", h.ds.ID, "sub/B.txt")
	require.NoError(t, err)
	require.NotNil(t, movedRow, "moved file must remain present in the KB under its new external_id")
	assert.Equal(t, orig.ID, movedRow.ID)
	assert.Equal(t, "B.txt", movedRow.Title)
	assert.Equal(t, "B.txt", movedRow.FileName)
	assert.Equal(t, "sub", movedRow.FolderPath)
	assert.Equal(t, "root/sub", movedRow.GetMetadata()["source_resource_id"])
}

func TestProcessSync_MovedFileSameContentPreservedInBatchSync(t *testing.T) {
	conn := &moveDedupBatchConnector{
		connectorType: types.ConnectorTypeYuque,
		items: []types.FetchedItem{{
			ExternalID:       "doc-old",
			Title:            "Guide.md",
			FileName:         "old/Guide.md",
			Content:          []byte("# Guide body"),
			SourceResourceID: "book-1",
		}},
	}
	h := newMoveDedupHarness(t, conn, true)

	log1 := h.runSync(t, "log-batch-1")
	require.Equal(t, 1, log1.ItemsCreated)

	orig, err := h.repo.FindByDataSourceExternalID(context.Background(), 1, "kb-1", h.ds.ID, "doc-old")
	require.NoError(t, err)
	require.NotNil(t, orig)

	conn.items = []types.FetchedItem{
		{
			ExternalID:       "doc-new",
			Title:            "Guide.md",
			FileName:         "new/Guide.md",
			Content:          []byte("# Guide body"),
			SourceResourceID: "book-2",
		},
		{
			ExternalID:       "doc-old",
			Title:            "Guide.md",
			IsDeleted:        true,
			SourceResourceID: "book-1",
		},
	}
	log2 := h.runSync(t, "log-batch-2")
	require.Equal(t, types.SyncLogStatusSuccess, log2.Status)
	assert.Equal(t, 0, log2.ItemsDeleted)
	assert.Equal(t, 0, log2.ItemsSkipped)
	assert.Equal(t, 1, log2.ItemsUpdated)

	movedRow, err := h.repo.FindByDataSourceExternalID(context.Background(), 1, "kb-1", h.ds.ID, "doc-new")
	require.NoError(t, err)
	require.NotNil(t, movedRow)
	assert.Equal(t, orig.ID, movedRow.ID)
	assert.Equal(t, "new", movedRow.FolderPath)
	assert.Equal(t, "book-2", movedRow.GetMetadata()["source_resource_id"])
}

func TestProcessSync_CopiedFileWithoutDeletionRemainsSkipped(t *testing.T) {
	conn := &moveDedupStreamingConnector{
		connectorType: "local_dir",
		items: []types.FetchedItem{{
			ExternalID:       "A.txt",
			Title:            "A.txt",
			FileName:         "A.txt",
			Content:          []byte("copied content"),
			SourceResourceID: "root",
		}},
	}
	h := newMoveDedupHarness(t, conn, true)
	require.Equal(t, 1, h.runSync(t, "log-copy-1").ItemsCreated)

	// Copy A.txt -> sub/B.txt while keeping A.txt alive (no IsDeleted).
	conn.items = []types.FetchedItem{{
		ExternalID:       "sub/B.txt",
		Title:            "B.txt",
		FileName:         "sub/B.txt",
		Content:          []byte("copied content"),
		SourceResourceID: "root/sub",
	}}
	log2 := h.runSync(t, "log-copy-2")
	assert.Equal(t, 1, log2.ItemsSkipped)
	assert.Equal(t, 0, log2.ItemsUpdated)
	assert.Equal(t, 0, log2.ItemsDeleted)

	orig, err := h.repo.FindByDataSourceExternalID(context.Background(), 1, "kb-1", h.ds.ID, "A.txt")
	require.NoError(t, err)
	require.NotNil(t, orig, "original row must stay under A.txt when not deleted")

	copyRow, err := h.repo.FindByDataSourceExternalID(context.Background(), 1, "kb-1", h.ds.ID, "sub/B.txt")
	require.NoError(t, err)
	assert.Nil(t, copyRow)
}

func TestProcessSync_MovedFileWithSyncDeletionsDisabledKeepsOriginal(t *testing.T) {
	conn := &moveDedupStreamingConnector{
		connectorType: "local_dir",
		items: []types.FetchedItem{{
			ExternalID:       "A.txt",
			Title:            "A.txt",
			FileName:         "A.txt",
			Content:          []byte("sync deletions off"),
			SourceResourceID: "root",
		}},
	}
	h := newMoveDedupHarness(t, conn, false)
	require.Equal(t, 1, h.runSync(t, "log-nodel-1").ItemsCreated)

	conn.items = []types.FetchedItem{
		{
			ExternalID:       "sub/B.txt",
			Title:            "B.txt",
			FileName:         "sub/B.txt",
			Content:          []byte("sync deletions off"),
			SourceResourceID: "root/sub",
		},
		{
			ExternalID:       "A.txt",
			Title:            "A.txt",
			IsDeleted:        true,
			SourceResourceID: "root",
		},
	}
	log2 := h.runSync(t, "log-nodel-2")
	assert.Equal(t, 1, log2.ItemsSkipped)
	assert.Equal(t, 0, log2.ItemsUpdated)
	assert.Equal(t, 0, log2.ItemsDeleted)

	orig, err := h.repo.FindByDataSourceExternalID(context.Background(), 1, "kb-1", h.ds.ID, "A.txt")
	require.NoError(t, err)
	require.NotNil(t, orig, "when SyncDeletions is disabled, original row must stay untouched")
}

func TestBuildMovedDuplicateTarget_IgnoresOtherDataSourceAndSameExternalID(t *testing.T) {
	ds := &types.DataSource{ID: "ds-1", TenantID: 1, KnowledgeBaseID: "kb-1", Type: "local_dir"}
	item := &types.FetchedItem{ExternalID: "sub/B.txt", FileName: "sub/B.txt", Title: "B.txt"}

	otherDSRow := &types.Knowledge{
		ID:       "k-other",
		Type:     "file",
		FileName: "A.txt",
		Metadata: types.JSON(`{"datasource_id":"ds-2","external_id":"A.txt"}`),
	}
	_, ok := buildMovedDuplicateTarget(ds, item, otherDSRow)
	assert.False(t, ok, "row owned by another data source must not be re-keyed")

	manualRow := &types.Knowledge{
		ID:       "k-manual",
		Type:     "file",
		FileName: "A.txt",
	}
	_, ok = buildMovedDuplicateTarget(ds, item, manualRow)
	assert.False(t, ok, "manually uploaded row must not be re-keyed")

	sameIDRow := &types.Knowledge{
		ID:       "k-same",
		Type:     "file",
		FileName: "B.txt",
		Metadata: types.JSON(`{"datasource_id":"ds-1","external_id":"sub/B.txt"}`),
	}
	_, ok = buildMovedDuplicateTarget(ds, item, sameIDRow)
	assert.False(t, ok, "same external_id is a retry/skip, not a move")
}
