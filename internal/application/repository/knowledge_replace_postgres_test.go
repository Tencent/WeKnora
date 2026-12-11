package repository

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func replacementPostgresDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_REPOSITORY_TEST_POSTGRES_DSN for PostgreSQL replacement tests")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	adminSQL, err := admin.DB()
	require.NoError(t, err)
	schema := "knowledge_replace_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() {
		require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
		require.NoError(t, adminSQL.Close())
	})
	separator := " "
	if strings.Contains(dsn, "://") {
		separator = "?"
		if strings.Contains(dsn, "?") {
			separator = "&"
		}
	}
	db, err := gorm.Open(postgres.Open(dsn+separator+"search_path="+schema), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.KnowledgeTagRelation{}))
	return db
}

func TestReplaceKnowledgePostgresRollbackAndCommit(t *testing.T) {
	db := replacementPostgresDB(t)
	ctx := context.Background()
	repo := NewKnowledgeRepository(db)
	old := &types.Knowledge{ID: "old", TenantID: 7, KnowledgeBaseID: "kb", Type: "file"}
	occupied := &types.Knowledge{ID: "occupied", TenantID: 7, KnowledgeBaseID: "kb", Type: "file"}
	require.NoError(t, repo.CreateKnowledge(ctx, old))
	require.NoError(t, repo.CreateKnowledge(ctx, occupied))
	old, err := repo.GetKnowledgeByID(ctx, 7, old.ID)
	require.NoError(t, err)
	require.NoError(t, repo.SetKnowledgeTags(ctx, old.ID, []string{"old-tag"}))
	replacement := &types.Knowledge{ID: occupied.ID, TenantID: 7, KnowledgeBaseID: "kb", Type: "file"}
	require.Error(t, repo.ReplaceKnowledge(ctx, old, replacement, []string{"new-tag"}))
	retained, err := repo.GetKnowledgeByID(ctx, 7, old.ID)
	require.NoError(t, err, "failed insertion must roll back the retirement")
	require.False(t, retained.DeletedAt.Valid)
	var tags []types.KnowledgeTagRelation
	require.NoError(t, db.Where("knowledge_id = ?", old.ID).Find(&tags).Error)
	require.Len(t, tags, 1)
	require.Equal(t, "old-tag", tags[0].TagID)
	replacement.ID = "new"
	require.NoError(t, repo.ReplaceKnowledge(ctx, old, replacement, []string{"new-tag"}))
	_, err = repo.GetKnowledgeByID(ctx, 7, old.ID)
	require.Error(t, err)
	_, err = repo.GetKnowledgeByID(ctx, 7, replacement.ID)
	require.NoError(t, err)
	tags = nil
	require.NoError(t, db.Where("knowledge_id = ?", replacement.ID).Find(&tags).Error)
	require.Len(t, tags, 1)
	require.Equal(t, "new-tag", tags[0].TagID)
	replacement.ID = "stale-replacement"
	require.ErrorContains(t, repo.ReplaceKnowledge(ctx, old, replacement, nil), "knowledge changed")
}

func notionPostgresFixture(t *testing.T) (
	*gorm.DB, interfaces.KnowledgeRepository, *types.Knowledge, *types.Knowledge,
) {
	t.Helper()
	db := replacementPostgresDB(t)
	// Exercise production-style JSONB formatting, not only a literal json string.
	require.NoError(t, db.Exec(`ALTER TABLE knowledges ALTER COLUMN metadata TYPE jsonb USING metadata::jsonb`).Error)
	require.NoError(t, db.AutoMigrate(&types.DataSource{}))
	require.NoError(t, db.Create(&types.DataSource{
		ID: "ds-1", TenantID: 7, KnowledgeBaseID: "kb-1", Type: types.ConnectorTypeNotion,
	}).Error)
	metadata := func(values map[string]string) types.JSON {
		data, err := json.Marshal(values)
		require.NoError(t, err)
		return types.JSON(data)
	}
	before := &types.Knowledge{
		ID: "old", TenantID: 7, KnowledgeBaseID: "kb-1", Type: "file", Channel: types.ChannelNotion,
		FilePath: "old.md", Metadata: metadata(map[string]string{
			"datasource_id": "ds-1", "external_id": "page:reference.md", "source_resource_id": "page",
			"channel": types.ChannelNotion, "object_type": "attachment",
		}),
	}
	repo := NewKnowledgeRepository(db)
	require.NoError(t, repo.CreateKnowledge(context.Background(), before))
	after := &types.Knowledge{
		ID: "new", TenantID: 7, KnowledgeBaseID: "kb-1", Type: "file", Channel: types.ChannelNotion,
		FilePath: "new.md", Metadata: metadata(map[string]string{
			"datasource_id": "ds-1", "external_id": types.SubtreeChildID("page", "file", "block"),
			"source_resource_id": "page", "channel": types.ChannelNotion, "object_type": "attachment",
			types.MetaKeyNotionPageID: "page", types.MetaKeyNotionBlockID: "block",
			types.MetaKeyLegacyExternalID:                 "page:reference.md",
			types.MetaKeyNotionIdentityAssignment:         "filename_fallback",
			types.MetaKeyNotionAttachmentSnapshotComplete: "true",
		}),
	}
	return db, repo, before, after
}

func TestNotionPostgresCanonicalLockAndSnapshotCAS(t *testing.T) {
	cases := []string{"concurrent-cold-create", "migration-rollback", "retirement-stale", "jsonb-snapshot"}
	for _, scenario := range cases {
		t.Run(scenario, func(t *testing.T) {
			db, repo, before, after := notionPostgresFixture(t)
			ctx := context.Background()
			if scenario == "concurrent-cold-create" {
				start := make(chan struct{})
				errors := make(chan error, 2)
				var workers sync.WaitGroup
				for _, id := range []string{"first", "second"} {
					workers.Add(1)
					go func(id string) {
						defer workers.Done()
						candidate := *after
						candidate.ID = id
						<-start
						errors <- repo.CreateKnowledge(ctx, &candidate)
					}(id)
				}
				close(start)
				workers.Wait()
				close(errors)
				accepted, rejected := 0, 0
				for err := range errors {
					if err == nil {
						accepted++
					} else {
						require.ErrorContains(t, err, "claimed concurrently")
						rejected++
					}
				}
				require.Equal(t, 1, accepted)
				require.Equal(t, 1, rejected)
				return
			}
			if scenario == "jsonb-snapshot" {
				require.Error(t, repo.ReplaceKnowledge(ctx, before, after, nil),
					"unreloaded JSONB is not an exact DB snapshot")
			}
			var err error
			before, err = repo.GetKnowledgeByID(ctx, 7, before.ID)
			require.NoError(t, err)
			if scenario == "retirement-stale" {
				require.NoError(t, repo.UpdateKnowledgeColumn(ctx, before.ID,
					"updated_at", before.UpdatedAt.Add(time.Second)))
				require.Error(t, repo.RetireNotionAttachment(ctx, before))
				before, err = repo.GetKnowledgeByID(ctx, 7, before.ID)
				require.NoError(t, err)
				require.NoError(t, repo.RetireNotionAttachment(ctx, before))
				require.Error(t, repo.RetireNotionAttachment(ctx, before))
				var retired types.Knowledge
				require.NoError(t, db.Unscoped().First(&retired, "id = ?", before.ID).Error)
				require.True(t, retired.DeletedAt.Valid)
				return
			}
			if scenario == "migration-rollback" {
				require.NoError(t, repo.CreateKnowledge(ctx, &types.Knowledge{
					ID: after.ID, TenantID: 7, KnowledgeBaseID: "kb-1", Type: "file",
				}))
				require.Error(t, repo.ReplaceKnowledge(ctx, before, after, nil))
				_, err = repo.GetKnowledgeByID(ctx, 7, before.ID)
				require.NoError(t, err)
				after.ID = "new-unique"
			}
			require.NoError(t, repo.ReplaceKnowledge(ctx, before, after, nil))
			_, err = repo.GetKnowledgeByID(ctx, 7, before.ID)
			require.Error(t, err)
			canonical, err := repo.GetKnowledgeByID(ctx, 7, after.ID)
			require.NoError(t, err)
			replacement := *canonical
			replacement.ID = "next-canonical"
			require.NoError(t, repo.ReplaceKnowledge(ctx, canonical, &replacement, nil))
		})
	}
}
