package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestWikiIdentityHistorySQLite(t *testing.T)   { wikiIdentityHistoryTest(t, "sqlite") }
func TestWikiIdentityHistoryPostgres(t *testing.T) { wikiIdentityHistoryTest(t, "postgres") }

func wikiIdentityHistoryTest(t *testing.T, dialect string) {
	db := syncdb.Open(t, dialect)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}))
	add := func(tenant uint64, kb, source, external, obj, status string, deleted bool) {
		meta, err := json.Marshal(map[string]string{"datasource_id": source, "external_id": external, "source_resource_id": "space:root", "obj_type": "file", "obj_token": obj})
		require.NoError(t, err)
		k := &types.Knowledge{ID: uuid.NewString(), TenantID: tenant, KnowledgeBaseID: kb, ParseStatus: status, Metadata: types.JSON(meta)}
		if deleted {
			k.DeletedAt = gorm.DeletedAt{Time: time.Now(), Valid: true}
		}
		require.NoError(t, db.Create(k).Error)
	}
	add(1, "kb", "source", "original", "object", "completed", false)
	add(1, "kb", "source", "shortcut", "object", "completed", false)
	add(2, "kb", "source", "other-tenant", "object", "completed", false)
	add(1, "other-kb", "source", "other-kb", "object", "completed", false)
	add(1, "kb", "other-source", "other-source", "object", "completed", false)
	add(1, "kb", "source", "failed", "object", "failed", false)
	add(1, "kb", "source", "deleted", "object", "completed", true)
	add(1, "kb", "source", "attachment:child", "object", "completed", false)
	add(1, "kb", "source", "missing-object", "", "completed", false)
	repo := &DataSourceRepository{db: db}
	history, err := repo.ListWikiIdentityHistory(context.Background(), 1, "kb", "source")
	require.NoError(t, err)
	require.ElementsMatch(t, []types.WikiPublishedIdentity{
		{ExternalID: "original", ResourceID: "space:root", ObjType: "file", ObjToken: "object"},
		{ExternalID: "shortcut", ResourceID: "space:root", ObjType: "file", ObjToken: "object"},
	}, history)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = repo.ListWikiIdentityHistory(ctx, 1, "kb", "source")
	require.ErrorIs(t, err, context.Canceled)
}
