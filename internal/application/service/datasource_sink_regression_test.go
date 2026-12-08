package service

import (
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// This fixture uses actual repository transactions and a synthetic processing
// boundary. No server/model is called. It also compiles on the fixed baseline.
type sinkFixtureKS struct {
	interfaces.KnowledgeService
	repo                   interfaces.KnowledgeRepository
	creates                int
	failCreate, failDelete bool
	afterCommit            bool
}

func (s *sinkFixtureKS) GetRepository() interfaces.KnowledgeRepository { return s.repo }
func (s *sinkFixtureKS) DeleteKnowledge(ctx context.Context, id string) error {
	if s.failDelete {
		return errors.New("fixture deletion unavailable")
	}
	return s.repo.DeleteKnowledge(ctx, 7, id)
}

func (s *sinkFixtureKS) CreateKnowledgeFromFile(ctx context.Context, kb string, _ *multipart.FileHeader,
	metadata map[string]string, _ *bool, filename string, _ []string, channel string,
	_ *types.KnowledgeProcessOverrides,
) (*types.Knowledge, error) {
	s.creates++
	if s.failCreate || metadata["external_id"] == "bad" || metadata["sink_external_id"] == "bad" {
		return nil, errors.New("fixture write unavailable")
	}
	id := uuid.NewString()
	if strings.HasPrefix(metadata["external_id"], "ordinary-candidate:") {
		id = strings.TrimPrefix(metadata["external_id"], "ordinary-candidate:")
	}
	raw, _ := json.Marshal(metadata)
	k := &types.Knowledge{
		ID: id, TenantID: 7, KnowledgeBaseID: kb, Channel: channel,
		Type: "file", FileName: filename, FilePath: "fixture/" + id, FileHash: "fixture-" + filename,
		ParseStatus: types.ParseStatusPending, Metadata: types.JSON(raw),
	}
	intent := types.KnowledgeDispatch{PayloadVersion: 1, Revision: k.FileHash, Task: types.DocumentProcessPayload{
		TenantID: k.TenantID, KnowledgeBaseID: kb, KnowledgeID: id, FilePath: k.FilePath,
		FileName: filename, DispatchID: "document-" + id, Attempt: 1,
	}}
	payload, _ := json.Marshal(intent)
	op := &types.TaskPendingOp{
		TenantID: 7, TaskType: types.TypeDocumentProcess, Scope: types.KnowledgeDispatchScope,
		ScopeID: id, DedupKey: "document-" + id, Op: "pending", Payload: payload, EnqueuedAt: time.Now().UTC(),
	}
	err := s.repo.(interfaces.KnowledgeDispatchRepository).AcceptKnowledgeDispatch(ctx, k, op)
	if err == nil && s.afterCommit {
		return nil, errors.New("fixture unknown commit response")
	}
	return k, err
}

type sinkRegressionFixture struct {
	db  *gorm.DB
	ds  *types.DataSource
	svc *DataSourceService
	ks  *sinkFixtureKS
	ctx context.Context
}

func newSinkRegressionFixture(t *testing.T, dialect string) *sinkRegressionFixture {
	t.Helper()
	db := syncdb.Open(t, dialect)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.TaskPendingOp{}))
	ds := &types.DataSource{
		ID: "sink-source", TenantID: 7, KnowledgeBaseID: "sink-kb", Type: "sink-fixture",
		Status: types.DataSourceStatusActive, SyncDeletions: true, SyncMode: types.SyncModeIncremental,
		Config:         types.JSON(`{"type":"sink-fixture"}`),
		LastSyncCursor: types.JSON(`{"connector_cursor":{"revision":"old"}}`),
	}
	require.NoError(t, db.Create(ds).Error)
	run := &types.SyncLog{
		ID: "sink-run", DataSourceID: ds.ID, TenantID: 7, Status: types.SyncLogStatusRunning,
		ExecutionGeneration: 1, ExecutionClaimed: true, StartedAt: time.Now().UTC(),
	}
	require.NoError(t, db.Create(run).Error)
	repo := repository.NewKnowledgeRepository(db)
	ks := &sinkFixtureKS{repo: repo}
	svc := &DataSourceService{
		knowledgeService: ks,
		dsRepo:           repository.NewDataSourceRepository(db),
		syncLogRepo:      repository.NewSyncLogRepository(db),

		tenantRepo: &processSyncTenantRepo{tenant: &types.Tenant{ID: 7}}, tagService: &processSyncTagService{},
	}
	ctx := types.WithSyncExecution(context.Background(),
		types.SyncExecution{
			DataSourceID: ds.ID,
			SyncLogID:    run.ID,
			TenantID:     7,
			Generation:   1,
		})
	ctx = types.WithExecutionTenant(ctx, 7)
	return &sinkRegressionFixture{db: db, ds: ds, svc: svc, ks: ks, ctx: ctx}
}

func (f *sinkRegressionFixture) old(t *testing.T) *types.Knowledge {
	t.Helper()
	raw,
		_ := json.Marshal(map[string]string{
		"datasource_id":      f.ds.ID,
		"external_id":        "doc",
		"source_resource_id": "resource",
	})
	k := &types.Knowledge{
		ID:              "accepted-old",
		TenantID:        7,
		KnowledgeBaseID: f.ds.KnowledgeBaseID,
		ParseStatus:     types.ParseStatusCompleted,
		Metadata:        types.JSON(raw),
	}
	require.NoError(t, f.db.Create(k).Error)
	return k
}

func TestOrdinarySinkRegression(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			t.Run("replacement_write_failure", func(t *testing.T) {
				f := newSinkRegressionFixture(t, dialect)
				old := f.old(t)
				f.ks.failCreate = true
				_,
					err := f.svc.ingestItem(f.ctx,
					f.ds,
					&types.FetchedItem{
						ExternalID: "doc",
						FileName:   "doc.md",
						Content:    []byte("new body"),
					},
					nil)
				require.Error(t, err)
				retained, err := f.ks.repo.GetKnowledgeByID(f.ctx, 7, old.ID)
				require.NoError(t, err, "replacement failure must retain accepted old content")
				require.Equal(t, types.ParseStatusCompleted, retained.ParseStatus)
			})
			t.Run("unknown_lookup", func(t *testing.T) {
				f := newSinkRegressionFixture(t, dialect)
				f.old(t)
				require.NoError(t,
					f.db.Callback().Query().Before("gorm:query").Register("fixture_lookup_failure",
						func(tx *gorm.DB) {
							if tx.Statement.Table == "knowledges" {
								_ = tx.AddError(errors.New("fixture lookup outcome unknown"))
							}
						}))
				_,
					err := f.svc.ingestItem(f.ctx,
					f.ds,
					&types.FetchedItem{
						ExternalID: "doc",
						FileName:   "doc.md",
						Content:    []byte("new body"),
					},
					nil)
				require.Error(t, err, "unknown lookup must reject source admission")
				require.Zero(t, f.ks.creates, "unknown lookup must never create another document")
			})
			t.Run("mixed_batch_cursor", func(t *testing.T) {
				f := newSinkRegressionFixture(t, dialect)
				f.old(t)
				f.ks.failDelete = true
				registry := datasource.NewConnectorRegistry()
				require.NoError(t, registry.Register(sinkFixtureConnector{}))
				f.svc.connectorRegistry = registry
				f.svc.kbService = &processSyncKBService{kb: &types.KnowledgeBase{ID: f.ds.KnowledgeBaseID, TenantID: 7}}
				payload,
					_ := json.Marshal(types.DataSourceSyncPayload{
					DataSourceID: f.ds.ID,
					TenantID:     7,
					SyncLogID:    "sink-run",
				})
				err := f.svc.processSyncAttempt(f.ctx, asynq.NewTask(types.TypeDataSourceSync, payload))
				require.Error(t, err, "mixed batch with failed write/deletion must remain unaccepted")
				var stored types.DataSource
				require.NoError(t, f.db.First(&stored, "id = ?", f.ds.ID).Error)
				require.JSONEq(t,
					string(f.ds.LastSyncCursor),
					string(stored.LastSyncCursor),
					"failed deletion must retain its old cursor baseline")
				var cursor struct {
					ConnectorCursor map[string]string `json:"connector_cursor"`
				}
				require.NoError(t, json.Unmarshal(stored.LastSyncCursor, &cursor))
				require.Equal(t,
					"old",
					cursor.ConnectorCursor["revision"],
					"mixed failure must not advance source cursor")
			})
		})
	}
}

type sinkFixtureConnector struct{ datasource.Connector }

func (sinkFixtureConnector) Type() string { return "sink-fixture" }
func (sinkFixtureConnector) FetchIncremental(
	context.Context,
	*types.DataSourceConfig,
	*types.SyncCursor,
) ([]types.FetchedItem, *types.SyncCursor, error) {
	return []types.FetchedItem{
		{ExternalID: "good", FileName: "good.md", Content: []byte("accepted body"), SourceResourceID: "resource"},
		{ExternalID: "bad", FileName: "bad.md", Content: []byte("failed body"), SourceResourceID: "resource"},
		{ExternalID: "doc", IsDeleted: true, SourceResourceID: "resource"},
	}, &types.SyncCursor{ConnectorCursor: map[string]interface{}{"revision": "new"}}, nil
}
