package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestWikiRootCheckpointSQLite(t *testing.T)   { wikiRootCheckpoint(t, "sqlite") }
func TestWikiRootCheckpointPostgres(t *testing.T) { wikiRootCheckpoint(t, "postgres") }

func wikiRootCheckpoint(t *testing.T, dialect string) {
	t.Setenv("SYSTEM_AES_KEY", "01234567890123456789012345678901")
	db := syncdb.Open(t, dialect)
	repo := NewDataSourceRepository(types.EnableLegacyReadGuards(db))
	for _, test := range []struct {
		name, state                        string
		roots                              []string
		changeSecret, changeSettings, keep bool
	}{
		{name: "add-original-before-published-shortcut", state: "active", roots: []string{"space:original", "space:shortcut"}, keep: true},
		{name: "new-system-source", state: "unmanaged", roots: []string{"space:original", "space:shortcut"}, keep: true},
		{name: "reorder", state: "active", roots: []string{"space:shortcut", "space:original"}, keep: true},
		{name: "remove-root", state: "active", roots: []string{"space:original"}},
		{name: "changed-credentials", state: "active", roots: []string{"space:shortcut"}, changeSecret: true},
		{name: "changed-settings", state: "active", roots: []string{"space:shortcut"}, changeSettings: true},
		{name: "repair-hold", state: "hold", roots: []string{"space:shortcut"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			cfg := &types.DataSourceConfig{Type: "feishu", ResourceIDs: []string{"space:shortcut"}, Credentials: map[string]interface{}{"app_id": "fixture", "app_secret": "fixture-secret"}}
			if test.name == "new-system-source" {
				cfg.Type = ""
				cfg.Credentials = map[string]interface{}{}
				cfg.Settings = map[string]interface{}{"credential_source": "system"}
			}
			if test.name == "reorder" {
				cfg.ResourceIDs = []string{"space:original", "space:shortcut"}
			}
			blob, err := cfg.ToJSON()
			require.NoError(t, err)
			checkpoint := types.JSON(`{"connector_cursor":{"space_node_times":{"space:shortcut":{"published-shortcut":"123"}}}}`)
			ds := &types.DataSource{ID: uuid.NewString(), TenantID: 1, KnowledgeBaseID: "kb", Type: "feishu", Config: blob, LegacyAccessState: test.state, Status: "active", LastSyncCursor: checkpoint}
			require.NoError(t, db.Create(ds).Error)
			log := &types.SyncLog{ID: uuid.NewString(), DataSourceID: ds.ID, TenantID: 1, Status: "running", ExecutionClaimed: true, ExecutionGeneration: 7}
			require.NoError(t, db.Create(log).Error)
			cfg.ResourceIDs = test.roots
			if test.changeSecret {
				cfg.Credentials["app_secret"] = "changed-secret"
			}
			if test.changeSettings {
				cfg.Settings = map[string]interface{}{"mode": "blocks"}
			}
			blob, err = cfg.ToJSON() // Fresh encryption nonce must not change identity.
			require.NoError(t, err)
			next := *ds
			next.Config = blob
			next.LastSyncCursor = types.JSON(`{"untrusted":"caller-checkpoint"}`)
			require.NoError(t, repo.Update(ctx, &next))
			stored, err := repo.FindByID(ctx, ds.ID)
			require.NoError(t, err)
			if test.keep {
				require.JSONEq(t, string(checkpoint), string(stored.LastSyncCursor))
			} else {
				require.Empty(t, stored.LastSyncCursor)
			}
			require.NoError(t, db.First(log, "id=?", log.ID).Error)
			require.Equal(t, "canceled", log.Status)
			require.False(t, log.ExecutionClaimed)
			require.EqualValues(t, 8, log.ExecutionGeneration)
			owner := types.SyncExecution{DataSourceID: ds.ID, SyncLogID: log.ID, TenantID: 1, Generation: 7}
			log.Status = types.SyncLogStatusRunning // The stale worker still holds its pre-cancel snapshot.
			written, err := (&SyncLogRepository{db: db}).WriteExecution(ctx, owner, ds, log, false)
			require.NoError(t, err)
			require.False(t, written, "previous scope cannot overwrite the retained checkpoint")
		})
	}
}
