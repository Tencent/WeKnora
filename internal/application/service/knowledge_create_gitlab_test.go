package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type gitLabKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	interfaces.KnowledgeDispatchRepository
	interfaces.OrdinarySinkRepository
}

func (r *gitLabKnowledgeRepo) GetKnowledgeTags(
	context.Context,
	[]string,
) (map[string][]*types.KnowledgeTag, error) {
	return map[string][]*types.KnowledgeTag{}, nil
}

func TestCreateKnowledgeFromFileGitLabPreservesSourcePaths(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	base := repository.NewKnowledgeRepository(db)
	repo := &gitLabKnowledgeRepo{
		KnowledgeRepository:         base,
		KnowledgeDispatchRepository: base.(interfaces.KnowledgeDispatchRepository),
		OrdinarySinkRepository:      base.(interfaces.OrdinarySinkRepository),
	}
	require.NoError(t, db.AutoMigrate(&types.TaskPendingOp{}))
	svc := &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1", TenantID: 1}},
		fileSvc:   &createKnowledgeFileServiceStub{},
		task:      &createKnowledgeTaskEnqueuerStub{},
	}
	ctx := newCreateKnowledgeFileContext()
	create := func(channel, source, file string) (*types.Knowledge, error) {
		t.Helper()
		metadata := map[string]string{}
		if source != "" {
			metadata["datasource_id"] = source
			metadata["external_id"] = "gitlab:instance:1:main:" + file
		}
		return svc.CreateKnowledgeFromFile(
			ctx,
			"kb-1",
			newMultipartFileHeader(t, "README.md", "# same content"),
			metadata,
			nil,
			"docs-main/"+file,
			nil,
			channel,
			nil,
		)
	}

	root, err := create(types.ConnectorTypeGitLab, "ds-1", "README.md")
	require.NoError(t, err)
	ds := &types.DataSource{
		ID:              "ds-1",
		TenantID:        1,
		KnowledgeBaseID: "kb-1",
		Type:            types.ConnectorTypeGitLab,
	}
	item := &types.FetchedItem{
		ExternalID: "gitlab:instance:1:main:a/b/c/d/e/README.md",
		FileName:   "docs-main/a/b/c/d/e/README.md",
		Content:    []byte("# same content"),
	}
	require.NoError(t, db.AutoMigrate(&types.DataSource{}, &types.SyncLog{}))
	require.NoError(t, db.Create(ds).Error)
	require.NoError(t, db.Create(&types.SyncLog{
		ID: "gitlab-sink-run", DataSourceID: ds.ID, TenantID: 1,
		Status: types.SyncLogStatusRunning, ExecutionClaimed: true, ExecutionGeneration: 1, StartedAt: time.Now().UTC(),
	}).Error)
	ctx = types.WithSyncExecution(ctx,
		types.SyncExecution{
			DataSourceID: ds.ID,
			TenantID:     1,
			SyncLogID:    "gitlab-sink-run",
			Generation:   1,
		})
	result := &types.SyncResult{}
	sourceService := &DataSourceService{knowledgeService: svc, syncLogRepo: repository.NewSyncLogRepository(db)}
	require.NoError(t, sourceService.applyFetchedItem(ctx, ds, item, nil, result))
	ops, err := repo.ListOrdinarySinks(ctx, 0, 10)
	require.NoError(t, err)
	require.Len(t, ops, 1)
	var receipt types.OrdinarySinkReceipt
	require.NoError(t, json.Unmarshal(ops[0].Payload, &receipt))
	require.NoError(t,
		db.Model(&types.Knowledge{}).Where("id = ?",
			receipt.KnowledgeID).UpdateColumn("parse_status",
			types.ParseStatusCompleted).Error)
	require.NoError(t, repo.PromoteOrdinarySink(ctx, &receipt))
	require.Equal(
		t,
		1,
		result.Created,
		"identical content at a different repository path must still be "+
			"imported",
	)
	require.Zero(t, result.Skipped)
	require.Zero(t, result.Failed)
	nested, err := repo.FindByDataSourceExternalID(
		ctx,
		ds.TenantID,
		ds.KnowledgeBaseID,
		ds.ID,
		item.ExternalID,
	)
	require.NoError(t, err)
	require.NotNil(t, nested)
	require.NotEqual(t, root.ID, nested.ID)
	require.Equal(t, "docs-main/a/b/c/d/e", nested.FolderPath)

	otherSource, err := create(types.ConnectorTypeGitLab, "ds-2", "README.md")
	require.NoError(t, err, "another data source must retain its own file")
	require.NotEqual(t, root.ID, otherSource.ID)

	duplicate, err := create(types.ConnectorTypeGitLab, "ds-1", "a/b/c/d/e/README.md")
	var dupErr *types.DuplicateKnowledgeError
	require.ErrorAs(t, err, &dupErr)
	require.Equal(t, nested.ID, duplicate.ID, "a retry must match this path's own knowledge")

	for _, channel := range []string{""} {
		_, err := create(channel, "ds-3", "another/README.md")
		require.ErrorAs(t, err, &dupErr, "other import channels retain content deduplication")
	}
	feishu, err := create(types.ConnectorTypeFeishu, "ds-3", "another/README.md")
	require.NoError(t, err, "Feishu keeps a separate durable source identity")
	require.NotEqual(t, root.ID, feishu.ID)
	replayed, err := create(types.ConnectorTypeFeishu, "ds-3", "another/README.md")
	require.ErrorAs(t, err, &dupErr)
	require.Equal(t, feishu.ID, replayed.ID)
	intent, err := repo.GetKnowledgeDispatch(ctx, 1, feishu.ID)
	require.NoError(t, err)
	require.Equal(t, "dispatched", intent.Op)
	_, err = create(types.ConnectorTypeGitLab, "", "missing-identity/README.md")
	require.ErrorAs(t, err, &dupErr, "incomplete source identity retains content deduplication")
}

func TestCreateKnowledgeFromFileConfluencePreservesCopiedPages(t *testing.T) {
	db := setupKnowledgeSharedAccessDB(t)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	repo := &gitLabKnowledgeRepo{KnowledgeRepository: repository.NewKnowledgeRepository(db)}
	svc := &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1"}},
		fileSvc:   &createKnowledgeFileServiceStub{},
		task:      &createKnowledgeTaskEnqueuerStub{},
	}
	ctx := newCreateKnowledgeFileContext()
	create := func(source, pageID string) (*types.Knowledge, error) {
		t.Helper()
		return svc.CreateKnowledgeFromFile(
			ctx,
			"kb-1",
			newMultipartFileHeader(t, "Overview.md", "# same body"),
			map[string]string{"datasource_id": source, "external_id": pageID},
			nil,
			"Overview-"+pageID+".md",
			nil,
			types.ChannelConfluence,
			nil,
		)
	}

	first, err := create("ds-1", "p1")
	require.NoError(t, err)
	second, err := create("ds-1", "p2")
	require.NoError(t, err, "copied Confluence pages with identical bodies must still be imported")
	require.NotEqual(t, first.ID, second.ID)

	duplicate, err := create("ds-1", "p2")
	var dupErr *types.DuplicateKnowledgeError
	require.ErrorAs(t, err, &dupErr)
	require.Equal(t, second.ID, duplicate.ID)
}
