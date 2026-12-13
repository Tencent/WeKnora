package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// localDirMoveChannel is the data source type used by the local directory
// connector. Kept as a literal so this regression compiles on both the base
// revision (where the connector/constant does not exist yet) and the fix.
const localDirMoveChannel = "local_dir"

// localDirMoveKnowledgeService embeds the real knowledge service so content
// dedup runs against the real repository, but records the delete fan-out
// without touching vector stores or storage backends.
type localDirMoveKnowledgeService struct {
	*knowledgeService
	deleted []string
}

func (k *localDirMoveKnowledgeService) DeleteKnowledge(_ context.Context, id string) error {
	k.deleted = append(k.deleted, id)
	return nil
}

func (k *localDirMoveKnowledgeService) DeleteKnowledgeList(_ context.Context, ids []string) error {
	k.deleted = append(k.deleted, ids...)
	return nil
}

// localDirMoveStream emits the new path first and the deletion of the old path
// afterwards, matching a local directory walk that discovers new files before
// reconciling the stale cursor entries.
type localDirMoveStream struct {
	items  []types.FetchedItem
	result *types.SyncCursor
}

func (localDirMoveStream) Type() string { return localDirMoveChannel }
func (localDirMoveStream) Validate(context.Context, *types.DataSourceConfig) error {
	return nil
}

func (localDirMoveStream) ListResources(context.Context, *types.DataSourceConfig, string) ([]types.Resource, error) {
	return nil, nil
}

func (localDirMoveStream) ResolveResourceAncestors(
	context.Context, *types.DataSourceConfig, []string,
) ([]string, error) {
	return nil, nil
}

func (localDirMoveStream) FetchAll(context.Context, *types.DataSourceConfig, []string) ([]types.FetchedItem, error) {
	return nil, nil
}

func (localDirMoveStream) FetchIncremental(
	context.Context, *types.DataSourceConfig, *types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	return nil, nil, nil
}

func (c *localDirMoveStream) FetchStream(
	ctx context.Context, _ *types.DataSourceConfig, _ *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	for i := range c.items {
		if err := h.Emit(ctx, c.items[i]); err != nil {
			return nil, err
		}
		if err := h.Checkpoint(ctx, c.result); err != nil {
			return nil, err
		}
	}
	return c.result, nil
}

// TestProcessSync_LocalDirMoveKeepsDocument reproduces a file move
// (A.txt -> sub/B.txt, content unchanged): the new path is emitted before the
// old path's deletion. The old row is still present at dedup time, so a
// KB-wide content check reports the new file as a duplicate; the deletion then
// removes the only row and the cursor records the new path, losing the document
// forever. Path-based data sources must scope content dedup to their source
// identity so the moved file is imported under its new external ID.
func TestProcessSync_LocalDirMoveKeepsDocument(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	const tenantID uint64 = 1
	const kbID = "kb-1"
	const dsID = "ds-local-dir"

	repo := repository.NewKnowledgeRepository(db)
	ks := &localDirMoveKnowledgeService{knowledgeService: &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: kbID, TenantID: tenantID}},
		fileSvc:   &createKnowledgeFileServiceStub{},
		task:      &createKnowledgeTaskEnqueuerStub{},
	}}

	ctx := newCreateKnowledgeFileContext()
	old, err := ks.CreateKnowledgeFromFile(
		ctx, kbID,
		newMultipartFileHeader(t, "A.txt", "same content"),
		map[string]string{"datasource_id": dsID, "external_id": "A.txt"},
		nil, "A.txt", nil, localDirMoveChannel, nil,
	)
	require.NoError(t, err)
	require.NotNil(t, old)

	nextCursor := &types.SyncCursor{ConnectorCursor: map[string]interface{}{
		"files": map[string]string{"sub/B.txt": "sha256-of-same-content"},
	}}
	connector := &localDirMoveStream{
		items: []types.FetchedItem{
			{ExternalID: "sub/B.txt", FileName: "sub/B.txt", Content: []byte("same content")},
			{ExternalID: "A.txt", Title: "A.txt", IsDeleted: true},
		},
		result: nextCursor,
	}

	configJSON, err := (&types.DataSourceConfig{Type: localDirMoveChannel}).ToJSON()
	require.NoError(t, err)
	ds := &types.DataSource{
		ID: dsID, TenantID: tenantID, KnowledgeBaseID: kbID, Name: "Local Dir",
		Type: localDirMoveChannel, Config: configJSON,
		SyncMode: types.SyncModeIncremental, Status: types.DataSourceStatusActive,
		SyncDeletions: true,
	}
	syncLog := &types.SyncLog{
		ID: "log-local-dir-move", DataSourceID: ds.ID, TenantID: tenantID,
		Status: types.SyncLogStatusRunning, StartedAt: time.Now().UTC(),
	}
	syncLogRepo := &processSyncSyncLogRepo{logs: map[string]*types.SyncLog{syncLog.ID: syncLog}}
	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(connector))

	svc := &DataSourceService{
		dsRepo:            newKBDeleteDSRepo(kbID, ds),
		syncLogRepo:       syncLogRepo,
		knowledgeService:  ks,
		kbService:         &processSyncKBService{kb: &types.KnowledgeBase{ID: kbID, TenantID: tenantID}},
		connectorRegistry: registry,
		tenantRepo:        &processSyncTenantRepo{tenant: &types.Tenant{ID: tenantID}},
		tagService:        &processSyncTagService{},
	}

	payload, err := json.Marshal(types.DataSourceSyncPayload{
		DataSourceID: ds.ID, TenantID: tenantID, SyncLogID: syncLog.ID,
	})
	require.NoError(t, err)
	require.NoError(t, svc.ProcessSync(context.Background(), asynq.NewTask(types.TypeDataSourceSync, payload)))

	updated := syncLogRepo.logs[syncLog.ID]
	require.NotNil(t, updated)
	require.Equal(t, types.SyncLogStatusSuccess, updated.Status)
	require.Equal(t, 1, updated.ItemsCreated)
	require.Equal(t, 1, updated.ItemsDeleted)
	require.Equal(t, 0, updated.ItemsSkipped)

	moved, err := repo.FindByDataSourceExternalID(ctx, tenantID, kbID, dsID, "sub/B.txt")
	require.NoError(t, err)
	require.NotNil(t, moved, "the moved file must remain in the knowledge base under its new path")
	require.Equal(t, "B.txt", moved.FileName)
	require.Equal(t, "sub", moved.FolderPath)

	gone, err := repo.FindByDataSourceExternalID(ctx, tenantID, kbID, dsID, "A.txt")
	require.NoError(t, err)
	require.Nil(t, gone, "the old path must be removed after the move")
}
