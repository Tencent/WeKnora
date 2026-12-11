package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type gitLabDurableOnlyStream struct {
	deletedItemConnector
	item types.FetchedItem
}

func (c *gitLabDurableOnlyStream) FetchStream(
	ctx context.Context, _ *types.DataSourceConfig, _ *types.SyncCursor, h datasource.StreamHandler,
) (*types.SyncCursor, error) {
	if err := h.Emit(ctx, c.item); err != nil {
		return nil, err
	}
	cursor := &types.SyncCursor{
		ConnectorCursor: map[string]interface{}{"projects": map[string]string{"1317": "fixed-head"}},
	}
	return cursor, h.Checkpoint(ctx, cursor)
}

// Exercise the real streaming completion path, including its earlier all-failed
// guard, rather than testing only streamingSyncOutcome in isolation.
func TestGitLabDurableOnlyStreamingSettlement(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		for _, state := range []string{types.DataSourceStatusActive, types.DataSourceStatusError} {
			t.Run(dialect+"/"+state, func(t *testing.T) {
				f := newSinkRegressionFixture(t, dialect)
				f.ds.Type, f.ds.Status = types.ConnectorTypeGitLab, state
				require.NoError(
					t,
					f.db.Model(f.ds).Updates(map[string]interface{}{"type": f.ds.Type, "status": state}).Error,
				)
				f.ks.failCreate = true
				log, err := f.svc.syncLogRepo.FindByID(f.ctx, "sink-run")
				require.NoError(t, err)
				config, err := f.ds.ParseConfig()
				require.NoError(t, err)
				connector := &gitLabDurableOnlyStream{item: gitLabFixtureItem(1)}
				err = f.svc.processSyncStreaming(
					f.ctx,
					connector,
					f.ds,
					log,
					config,
					types.DataSourceSyncPayload{
						DataSourceID: f.ds.ID,
						TenantID:     f.ds.TenantID,
						SyncLogID:    log.ID,
					},
					false,
				)
				require.NoError(t, err)
				stored, err := f.svc.syncLogRepo.FindByID(f.ctx, log.ID)
				require.NoError(t, err)
				require.Equal(t, types.SyncLogStatusPartial, stored.Status)
				require.False(t, stored.ExecutionClaimed)
				require.Equal(t, 1, stored.ItemsFailed)
				require.Zero(t, stored.ItemsCreated)
				var result types.SyncResult
				require.NoError(t, json.Unmarshal(stored.Result, &result))
				require.Equal(t, 1, result.DurableItemFailures)
				current, err := f.svc.dsRepo.FindByID(f.ctx, f.ds.ID)
				require.NoError(t, err)
				require.Equal(t, types.DataSourceStatusActive, current.Status)
				cursor, err := current.ParseSyncCursor()
				require.NoError(t, err)
				require.Equal(t, map[string]interface{}{"1317": "fixed-head"}, cursor.ConnectorCursor["projects"])
				var operation types.TaskPendingOp
				require.NoError(t, f.db.Where("scope=?", types.GitLabItemRetryScope).Take(&operation).Error)
				require.Equal(t, "pending", operation.Op)
				require.Equal(t, 1, operation.FailCount)
				var documents int64
				require.NoError(t, f.db.Model(&types.Knowledge{}).Count(&documents).Error)
				require.Zero(t, documents, "a durable refusal never pretends to create a document")
			})
		}
	}
}

func TestGitLabAllFailedTraversalRequiresDurableOwnership(t *testing.T) {
	for _, owned := range []int{0, 1, 2} {
		result := &types.SyncResult{Total: 2, Failed: 2, DurableItemFailures: owned}
		err := allFetchedItemsFailedError(result)
		if owned == 2 {
			require.NoError(t, err)
		} else {
			require.Error(t, err, "every failed item needs a committed compensation owner")
		}
	}
}
