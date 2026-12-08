package service

import (
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func sinkStore(f *sinkRegressionFixture) interfaces.OrdinarySinkRepository {
	return f.ks.repo.(interfaces.OrdinarySinkRepository)
}

func sinkItem() *types.FetchedItem {
	return &types.FetchedItem{
		ExternalID:       "doc",
		SourceResourceID: "resource",
		FileName:         "doc.md",
		Content:          []byte("new version"),
	}
}

func sinkReceipt(t *testing.T, f *sinkRegressionFixture) *types.OrdinarySinkReceipt {
	t.Helper()
	ops, err := sinkStore(f).ListOrdinarySinks(f.ctx, 0, 10)
	require.NoError(t, err)
	require.Len(t, ops, 1)
	var receipt types.OrdinarySinkReceipt
	require.NoError(t, json.Unmarshal(ops[0].Payload, &receipt))
	return &receipt
}

func TestOrdinarySinkLifecycle(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			t.Run("restart_failed_then_completed_replacement", func(t *testing.T) {
				f := newSinkRegressionFixture(t, dialect)
				f.old(t)
				item := sinkItem()
				updated, err := f.svc.ingestItem(f.ctx, f.ds, item, nil)
				require.NoError(t, err)
				require.True(t, updated)
				receipt := sinkReceipt(t, f)
				require.NoError(t,
					f.db.Model(&types.Knowledge{}).Where("id = ?",
						receipt.KnowledgeID).UpdateColumn("parse_status",
						types.ParseStatusFailed).Error)
				restarted := &DataSourceService{
					knowledgeService: &sinkFixtureKS{repo: repository.NewKnowledgeRepository(f.db)},
					syncLogRepo:      repository.NewSyncLogRepository(f.db),
				}
				_, err = restarted.ingestItem(f.ctx, f.ds, item, nil)
				require.NoError(t, err, "durable failed model receipt is accepted without replay")
				require.Equal(t, 1, f.ks.creates)
				require.NoError(t, finishOrdinarySink(f.ctx, f.ks, sinkStore(f), receipt))
				_, err = f.ks.repo.GetKnowledgeByID(f.ctx, 7, "accepted-old")
				require.NoError(t, err, "parse failure must keep old accepted content")
				// Synthetic completion, not a model invocation.
				require.NoError(t,
					f.db.Model(&types.Knowledge{}).Where("id = ?",
						receipt.KnowledgeID).UpdateColumn("parse_status",
						types.ParseStatusCompleted).Error)
				f.ks.failDelete = true
				require.Error(t, finishOrdinarySink(f.ctx, f.ks, sinkStore(f), receipt))
				f.ks.failDelete = false
				require.NoError(t, finishOrdinarySink(f.ctx, f.ks, sinkStore(f), receipt))
				require.NoError(t, finishOrdinarySink(f.ctx, f.ks, sinkStore(f), receipt), "continuation is idempotent")
				_, err = f.ks.repo.GetKnowledgeByID(f.ctx, 7, "accepted-old")
				require.ErrorIs(t, err, repository.ErrKnowledgeNotFound)
				current, err := f.ks.repo.FindByDataSourceExternalID(f.ctx, 7, f.ds.KnowledgeBaseID, f.ds.ID, "doc")
				require.NoError(t, err)
				require.Equal(t, receipt.KnowledgeID, current.ID)
				other := *item
				other.Content = []byte("next version")
				_, err = f.svc.ingestItem(f.ctx, f.ds, &other, nil)
				require.NoError(t, err)
			})
			t.Run("commit_response_unknown_and_duplicate_deliveries", func(t *testing.T) {
				f := newSinkRegressionFixture(t, dialect)
				f.ks.afterCommit = true
				_, err := f.svc.ingestItem(f.ctx, f.ds, sinkItem(), nil)
				require.NoError(t, err, "authoritative row and intent prove committed admission")
				f.ks.afterCommit = false
				var wg sync.WaitGroup
				errs := make(chan error, 4)
				for range 4 {
					wg.Add(1)
					go func() {
						defer wg.Done()
						_,
							err := f.svc.ingestItem(f.ctx,
							f.ds,
							sinkItem(),
							nil)
						errs <- err
					}()
				}
				wg.Wait()
				close(errs)
				for err := range errs {
					if err != nil {
						require.ErrorContains(t, err, "already processing")
					}
				}
				_, err = f.svc.ingestItem(f.ctx, f.ds, sinkItem(), nil)
				require.NoError(t, err, "busy duplicate delivery retries the same persisted receipt")
				require.Equal(t, 1, f.ks.creates)
				var count int64
				require.NoError(t,
					f.db.Model(&types.TaskPendingOp{}).Where("scope = ?",
						types.KnowledgeDispatchScope).Count(&count).Error)
				require.EqualValues(t, 1, count)
			})
			t.Run("stale_generation_and_scope_binding", func(t *testing.T) {
				f := newSinkRegressionFixture(t, dialect)
				require.NoError(t,
					f.db.Model(&types.SyncLog{}).Where("id = ?",
						"sink-run").UpdateColumn("execution_generation",
						2).Error)
				_, err := f.svc.ingestItem(f.ctx, f.ds, sinkItem(), nil)
				require.ErrorIs(t, err, types.ErrStaleSyncExecution)
				require.Zero(t, f.ks.creates)
				current := types.WithSyncExecution(f.ctx,
					types.SyncExecution{
						TenantID:     7,
						DataSourceID: f.ds.ID,
						SyncLogID:    "sink-run",
						Generation:   2,
					})
				requested := &types.OrdinarySinkReceipt{
					TenantID:        7,
					KnowledgeBaseID: "foreign-kb",
					DataSourceID:    f.ds.ID,
					ExternalID:      "doc",
					KnowledgeID:     "candidate",
				}
				_, err = sinkStore(f).PrepareOrdinarySink(current, requested)
				require.ErrorIs(t, err, types.ErrStaleSyncExecution)
				require.NoError(t,
					f.db.Model(&types.DataSource{}).Where("id = ?",
						f.ds.ID).UpdateColumn("type",
						"feishu").Error)
				requested.KnowledgeBaseID = f.ds.KnowledgeBaseID
				_, err = sinkStore(f).PrepareOrdinarySink(current, requested)
				require.ErrorIs(t, err, types.ErrStaleSyncExecution)
			})
			t.Run("hard_delete_failure_restart_exact_id", func(t *testing.T) {
				f := newSinkRegressionFixture(t, dialect)
				f.old(t)
				fail := true
				require.NoError(t,
					f.db.Callback().Delete().Before("gorm:delete").Register("fixture_hard_delete",
						func(tx *gorm.DB) {
							if fail && tx.Statement.Unscoped && tx.Statement.Table == "knowledges" {
								_ = tx.AddError(errors.New("fixture hard-delete failure"))
							}
						}))
				item := &types.FetchedItem{ExternalID: "doc", IsDeleted: true}
				require.Error(t, f.svc.applyFetchedItem(f.ctx, f.ds, item, nil, &types.SyncResult{}))
				var held types.Knowledge
				require.NoError(t, f.db.Unscoped().First(&held, "id = ?", "accepted-old").Error)
				require.True(t, held.DeletedAt.Valid)
				fail = false
				restarted := &DataSourceService{
					knowledgeService: &sinkFixtureKS{repo: repository.NewKnowledgeRepository(f.db)},
					syncLogRepo:      repository.NewSyncLogRepository(f.db),
				}
				result := &types.SyncResult{}
				require.NoError(t, restarted.applyFetchedItem(f.ctx, f.ds, item, nil, result))
				require.Equal(t, 1, result.Deleted)
				var count int64
				require.NoError(t, f.db.Unscoped().Model(&types.Knowledge{}).Count(&count).Error)
				require.Zero(t, count)
				result = &types.SyncResult{}
				require.NoError(t, restarted.applyFetchedItem(f.ctx, f.ds, item, nil, result))
				require.Equal(t, 1, result.Skipped)
			})
		})
	}
}

// URL fixture observes source metadata before atomic admission, rather than
// emulating the obsolete post-enqueue metadata patch.
type sinkURLFixture struct {
	*sinkFixtureKS
	metadata map[string]string
}

func (s *sinkURLFixture) CreateKnowledgeFromURL(ctx context.Context, kb, _, filename, _ string, _ *bool,
	_ string, tags []string, channel string, _ *types.KnowledgeProcessOverrides,
) (*types.Knowledge, error) {
	admission := ctx.Value(ordinaryFileAdmissionKey{}).(ordinarySinkAdmission)
	s.metadata = admission.Metadata
	return s.CreateKnowledgeFromFile(ctx,
		kb,
		&multipart.FileHeader{},
		admission.Metadata,
		nil,
		filename,
		tags,
		channel,
		nil)
}

func testOrdinaryURLMetadata(t *testing.T, withTimes bool) {
	f := newSinkRegressionFixture(t, "sqlite")
	urlKS := &sinkURLFixture{sinkFixtureKS: f.ks}
	f.svc.knowledgeService = urlKS
	item := &types.FetchedItem{ExternalID: "url:1", URL: "https://example.com/doc", FileName: "doc.html"}
	if withTimes {
		item.UpdatedAt = time.Date(2023, 4, 4, 22, 7, 8, 0, time.UTC)
		item.CreatedAt = time.Date(2021, 1, 2, 3, 4, 5, 0, time.UTC)
	}
	_, err := f.svc.ingestItem(f.ctx, f.ds, item, nil)
	require.NoError(t, err)
	require.Equal(t, f.ds.ID, urlKS.metadata["datasource_id"])
	require.Equal(t, item.ExternalID, urlKS.metadata["sink_external_id"])
	if withTimes {
		require.Equal(t, "2023-04-04T22:07:08Z", urlKS.metadata["source_updated_at"])
		require.Equal(t, "2021-01-02T03:04:05Z", urlKS.metadata["source_created_at"])
	} else {
		require.NotContains(t, urlKS.metadata, "source_updated_at")
		require.NotContains(t, urlKS.metadata, "source_created_at")
	}
}

func TestOrdinarySinkUnknownProcessingNeverReplays(t *testing.T) {
	f := newSinkRegressionFixture(t, "sqlite")
	f.old(t)
	_, err := f.svc.ingestItem(f.ctx, f.ds, sinkItem(), nil)
	require.NoError(t, err)
	receipt := sinkReceipt(t, f)
	repo := f.ks.repo.(interfaces.KnowledgeDispatchRepository)
	op, err := repo.GetKnowledgeDispatch(f.ctx, 7, receipt.KnowledgeID)
	require.NoError(t, err)
	var intent types.KnowledgeDispatch
	require.NoError(t, json.Unmarshal(op.Payload, &intent))
	require.NoError(t, repo.SetKnowledgeDispatchState(f.ctx, op.ID, "processing"))
	payload, err := json.Marshal(intent.Task)
	require.NoError(t, err)
	// Nil model/parser/chunk services make any physical replay fail this test.
	worker := &knowledgeService{repo: f.ks.repo}
	require.NoError(t,
		worker.processDurableDocument(f.ctx,
			asynq.NewTask(types.TypeDocumentProcess,
				payload),
			intent.Task))
	current, err := repo.GetKnowledgeDispatch(f.ctx, 7, receipt.KnowledgeID)
	require.NoError(t, err)
	require.Equal(t, "attention", current.Op)
	require.Error(t,
		worker.processDurableDocument(f.ctx,
			asynq.NewTask(types.TypeDocumentProcess,
				payload),
			intent.Task))
	_, err = f.ks.repo.GetKnowledgeByID(f.ctx, 7, "accepted-old")
	require.NoError(t, err)
}

func TestOrdinarySinkDeletionUnknownAcknowledgement(t *testing.T) {
	f := newSinkRegressionFixture(t, "sqlite")
	_, err := f.svc.ingestItem(f.ctx, f.ds, sinkItem(), nil)
	require.NoError(t, err)
	receipt := sinkReceipt(t, f)
	store := sinkStore(f)
	target, err := store.OrdinaryDeletionTarget(f.ctx, f.ds, "doc")
	require.NoError(t, err)
	require.Equal(t, receipt.KnowledgeID, target.ID)
	// Hard deletion committed; its success response/receipt update was lost.
	require.NoError(t, f.ks.repo.HardDeleteKnowledge(f.ctx, 7, target.ID))
	target, err = store.OrdinaryDeletionTarget(f.ctx, f.ds, "doc")
	require.NoError(t, err)
	require.Nil(t, target)
	ops, err := store.ListOrdinarySinks(f.ctx, 0, 10)
	require.NoError(t, err)
	require.Empty(t, ops, "completed deletion cannot leave a phantom accepted continuation")
	changed := sinkItem()
	changed.Content = []byte("new body after deletion")
	_, err = f.svc.ingestItem(f.ctx, f.ds, changed, nil)
	require.NoError(t, err)
}
