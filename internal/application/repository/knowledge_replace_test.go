package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func replacementFixture(t *testing.T) (*gorm.DB, interfaces.KnowledgeRepository, *types.Knowledge, *types.Knowledge) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "replacement.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.KnowledgeTagRelation{}))
	repo := NewKnowledgeRepository(db)
	before := &types.Knowledge{
		ID: "old", TenantID: 7, KnowledgeBaseID: "kb-1", Type: "file",
		FilePath: "old.md", ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
		Metadata: types.JSON(`{"datasource_id":"ds-1","external_id":"doc-1"}`),
	}
	require.NoError(t, repo.CreateKnowledge(context.Background(), before))
	before, err = repo.GetKnowledgeByID(context.Background(), 7, before.ID)
	require.NoError(t, err)
	after := &types.Knowledge{
		ID: "new", TenantID: 7, KnowledgeBaseID: "kb-1", Type: "file",
		FilePath: "new.md", ParseStatus: types.ParseStatusPending, Metadata: before.Metadata,
	}
	return db, repo, before, after
}

func TestReplaceKnowledgeRollsBackRetirementWhenInsertFails(t *testing.T) {
	db, repo, before, after := replacementFixture(t)
	require.NoError(t, db.Exec(`CREATE TRIGGER fail_replacement BEFORE INSERT ON knowledges
		WHEN NEW.id = 'new' BEGIN SELECT RAISE(FAIL, 'forced insert failure'); END`).Error)

	err := repo.ReplaceKnowledge(context.Background(), before, after, nil)
	require.ErrorContains(t, err, "forced insert failure")
	persisted, err := repo.GetKnowledgeByID(context.Background(), 7, before.ID)
	require.NoError(t, err)
	require.Equal(t, "old.md", persisted.FilePath)
	require.Equal(t, types.ParseStatusCompleted, persisted.ParseStatus)
	require.False(t, persisted.DeletedAt.Valid)
	_, err = repo.GetKnowledgeByID(context.Background(), 7, after.ID)
	require.Error(t, err)
}

func TestReplaceKnowledgeCommitsBothRowsAndRejectsStaleReplacement(t *testing.T) {
	db, repo, before, after := replacementFixture(t)
	require.NoError(t, repo.ReplaceKnowledge(context.Background(), before, after, nil))
	_, err := repo.GetKnowledgeByID(context.Background(), 7, before.ID)
	require.Error(t, err)
	persisted, err := repo.GetKnowledgeByID(context.Background(), 7, after.ID)
	require.NoError(t, err)
	require.Equal(t, after.Metadata, persisted.Metadata)
	var retired types.Knowledge
	require.NoError(t, db.Unscoped().First(&retired, "id = ?", before.ID).Error)
	require.True(t, retired.DeletedAt.Valid, "retain a tombstone until resource cleanup succeeds")

	after.ID = "racing-replacement"
	require.ErrorContains(t, repo.ReplaceKnowledge(context.Background(), before, after, nil), "knowledge changed")
	var count int64
	require.NoError(t, db.Model(&types.Knowledge{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
}

func TestReplaceKnowledgeRejectsChangedOrForeignSnapshot(t *testing.T) {
	for _, change := range []string{"updated", "tenant", "kb", "same-id", "delete-failure"} {
		t.Run(change, func(t *testing.T) {
			db, repo, before, after := replacementFixture(t)
			switch change {
			case "updated":
				require.NoError(t, repo.UpdateKnowledgeColumn(context.Background(), before.ID,
					"updated_at", before.UpdatedAt.Add(time.Second)))
			case "tenant":
				after.TenantID++
			case "kb":
				after.KnowledgeBaseID = "kb-other"
			case "same-id":
				after.ID = before.ID
			case "delete-failure":
				require.NoError(t, db.Exec(`CREATE TRIGGER fail_retirement BEFORE UPDATE OF deleted_at ON knowledges
					BEGIN SELECT RAISE(FAIL, 'forced delete failure'); END`).Error)
			}
			require.Error(t, repo.ReplaceKnowledge(context.Background(), before, after, nil))
			_, err := repo.GetKnowledgeByID(context.Background(), 7, before.ID)
			require.NoError(t, err)
			var count int64
			require.NoError(t, db.Unscoped().Model(&types.Knowledge{}).Count(&count).Error)
			require.EqualValues(t, 1, count)
		})
	}
}

func TestCheckKnowledgeExistsExcludesOnlyReplacementSource(t *testing.T) {
	for _, kind := range []string{"file", "url"} {
		t.Run(kind, func(t *testing.T) {
			_, repo, before, _ := replacementFixture(t)
			require.NoError(t, repo.UpdateKnowledgeColumns(context.Background(), before.ID,
				map[string]interface{}{
					"type": kind, "file_hash": "same-hash", "file_type": "md", "source": "https://example.com/doc",
				}))
			params := &types.KnowledgeCheckParams{
				Type: kind, FileHash: "same-hash", FileType: "md",
				URL: "https://example.com/doc", ExcludeKnowledgeID: before.ID,
			}
			exists, _, err := repo.CheckKnowledgeExists(context.Background(), 7, "kb-1", params)
			require.NoError(t, err)
			require.False(t, exists)
			other := &types.Knowledge{
				ID: "other", TenantID: 7, KnowledgeBaseID: "kb-1", Type: kind,
				FileHash: "same-hash", FileType: "md", Source: params.URL, ParseStatus: types.ParseStatusCompleted,
			}
			require.NoError(t, repo.CreateKnowledge(context.Background(), other))
			exists, duplicate, err := repo.CheckKnowledgeExists(context.Background(), 7, "kb-1", params)
			require.NoError(t, err)
			require.True(t, exists)
			require.Equal(t, other.ID, duplicate.ID)
		})
	}
}

func TestReplaceKnowledgeTagsCommitOrRollbackWithRows(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "commit", true: "tag failure"}[fail], func(t *testing.T) {
			db, repo, before, after := replacementFixture(t)
			require.NoError(t, repo.SetKnowledgeTags(context.Background(), before.ID, []string{"old-tag"}))
			if fail {
				require.NoError(t, db.Exec(`CREATE TRIGGER fail_new_tags BEFORE INSERT ON knowledge_tag_relations
					WHEN NEW.knowledge_id = 'new' BEGIN SELECT RAISE(FAIL, 'forced tag failure'); END`).Error)
			}
			err := repo.ReplaceKnowledge(context.Background(), before, after, []string{"new-tag"})
			if fail {
				require.ErrorContains(t, err, "forced tag failure")
				_, err = repo.GetKnowledgeByID(context.Background(), 7, before.ID)
				require.NoError(t, err)
				_, err = repo.GetKnowledgeByID(context.Background(), 7, after.ID)
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			var relations []types.KnowledgeTagRelation
			require.NoError(t, db.Where("knowledge_id = ?", after.ID).Find(&relations).Error)
			if fail {
				require.Empty(t, relations)
			} else {
				require.Len(t, relations, 1)
				require.Equal(t, "new-tag", relations[0].TagID)
			}
		})
	}
}

func notionReplacementFixture(t *testing.T) (
	*gorm.DB, interfaces.KnowledgeRepository, *types.Knowledge, *types.Knowledge,
) {
	t.Helper()
	db, repo, before, after := replacementFixture(t)
	require.NoError(t, db.AutoMigrate(&types.DataSource{}))
	require.NoError(t, db.Create(&types.DataSource{
		ID: "ds-1", TenantID: 7, KnowledgeBaseID: "kb-1", Type: types.ConnectorTypeNotion,
	}).Error)
	metadata := func(values map[string]string) types.JSON {
		data, err := json.Marshal(values)
		require.NoError(t, err)
		return types.JSON(data)
	}
	before.Channel = types.ChannelNotion
	before.Metadata = metadata(map[string]string{
		"datasource_id": "ds-1", "external_id": "page:reference.md", "source_resource_id": "page",
		"channel": types.ChannelNotion, "object_type": "attachment",
	})
	require.NoError(t, repo.UpdateKnowledge(context.Background(), before))
	before, err := repo.GetKnowledgeByID(context.Background(), before.TenantID, before.ID)
	require.NoError(t, err)
	after.Channel = types.ChannelNotion
	after.Metadata = metadata(map[string]string{
		"datasource_id": "ds-1", "external_id": types.SubtreeChildID("page", "file", "block"),
		"source_resource_id": "page", "channel": types.ChannelNotion, "object_type": "attachment",
		types.MetaKeyNotionPageID: "page", types.MetaKeyNotionBlockID: "block",
		types.MetaKeyLegacyExternalID: "page:reference.md", types.MetaKeyNotionIdentityAssignment: "filename_fallback",
		types.MetaKeyNotionAttachmentSnapshotComplete: "true",
	})
	return db, repo, before, after
}

func TestNotionCanonicalCreateRejectsAnotherLiveOwner(t *testing.T) {
	_, repo, _, canonical := notionReplacementFixture(t)
	require.NoError(t, repo.CreateKnowledge(context.Background(), canonical))
	other := *canonical
	other.ID = "second-owner"
	require.Error(t, repo.CreateKnowledge(context.Background(), &other))
	live, err := repo.FindByDataSourceExternalID(context.Background(), 7, "kb-1", "ds-1",
		types.SubtreeChildID("page", "file", "block"))
	require.NoError(t, err)
	require.Equal(t, canonical.ID, live.ID)
}

func TestNotionCanonicalReplacementDoesNotRetireLegacyWhenTargetWasClaimed(t *testing.T) {
	_, repo, before, canonical := notionReplacementFixture(t)
	claimed := *canonical
	claimed.ID = "already-claimed"
	require.NoError(t, repo.CreateKnowledge(context.Background(), &claimed))
	require.Error(t, repo.ReplaceKnowledge(context.Background(), before, canonical, nil))
	live, err := repo.GetKnowledgeByID(context.Background(), 7, before.ID)
	require.NoError(t, err)
	require.Equal(t, before.Metadata, live.Metadata)
}

func TestNotionCanonicalReplacementCommitsAndRejectsMetadataChangedWithoutTimestamp(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprintf("metadata-changed=%t", changed), func(t *testing.T) {
			db, repo, before, after := notionReplacementFixture(t)
			if changed {
				metadata := before.GetMetadata()
				metadata["extra"] = "changed after snapshot"
				data, err := json.Marshal(metadata)
				require.NoError(t, err)
				require.NoError(t, db.Model(&types.Knowledge{}).Where("id = ?", before.ID).
					UpdateColumn("metadata", types.JSON(data)).Error)
				current, err := repo.GetKnowledgeByID(context.Background(), 7, before.ID)
				require.NoError(t, err)
				require.True(t, current.UpdatedAt.Equal(before.UpdatedAt))
			}
			err := repo.ReplaceKnowledge(context.Background(), before, after, nil)
			if changed {
				require.Error(t, err)
				live, err := repo.GetKnowledgeByID(context.Background(), 7, before.ID)
				require.NoError(t, err)
				require.Equal(t, "page:reference.md", live.GetMetadata()["external_id"])
				return
			}
			require.NoError(t, err)
			_, err = repo.GetKnowledgeByID(context.Background(), 7, before.ID)
			require.Error(t, err)
			live, err := repo.GetKnowledgeByID(context.Background(), 7, after.ID)
			require.NoError(t, err)
			require.Equal(t, after.Metadata, live.Metadata)
			var count int64
			require.NoError(t, db.Model(&types.Knowledge{}).Count(&count).Error)
			require.EqualValues(t, 1, count)
		})
	}
}

func TestNotionRetirementRequiresExactSnapshotAndScope(t *testing.T) {
	cases := []string{"none", "timestamp", "metadata", "source-tenant", "source-kb", "source-type", "delete"}
	for _, changed := range cases {
		t.Run(changed, func(t *testing.T) {
			db, repo, before, _ := notionReplacementFixture(t)
			switch changed {
			case "timestamp":
				require.NoError(t, repo.UpdateKnowledgeColumn(context.Background(), before.ID,
					"updated_at", before.UpdatedAt.Add(time.Second)))
			case "metadata":
				require.NoError(t, db.Model(&types.Knowledge{}).Where("id = ?", before.ID).
					UpdateColumn("metadata", types.JSON(`{}`)).Error)
			case "source-tenant":
				require.NoError(t, db.Model(&types.DataSource{}).Where("id = ?", "ds-1").
					UpdateColumn("tenant_id", 8).Error)
			case "source-kb":
				require.NoError(t, db.Model(&types.DataSource{}).Where("id = ?", "ds-1").
					UpdateColumn("knowledge_base_id", "other").Error)
			case "source-type":
				require.NoError(t, db.Model(&types.DataSource{}).Where("id = ?", "ds-1").
					UpdateColumn("type", "rss").Error)
			case "delete":
				require.NoError(t, db.Exec(`CREATE TRIGGER fail_notion_retire BEFORE UPDATE OF deleted_at ON knowledges
					BEGIN SELECT RAISE(FAIL, 'forced retirement failure'); END`).Error)
			}
			err := repo.RetireNotionAttachment(context.Background(), before)
			if changed == "none" {
				require.NoError(t, err)
				var retired types.Knowledge
				require.NoError(t, db.Unscoped().First(&retired, "id = ?", before.ID).Error)
				require.True(t, retired.DeletedAt.Valid)
				require.Equal(t, before.FilePath, retired.FilePath)
				return
			}
			require.Error(t, err)
			_, err = repo.GetKnowledgeByID(context.Background(), 7, before.ID)
			require.NoError(t, err)
		})
	}
}

func TestNotionLegacyFilenameMarkerDoesNotBecomeCanonicalNamespace(t *testing.T) {
	for _, fileName := range []string{"reference#file#part.md", "#file#part.md", "reference:with#file#part.md"} {
		t.Run(fileName, func(t *testing.T) {
			_, repo, before, after := notionReplacementFixture(t)
			metadata := before.GetMetadata()
			metadata["external_id"] = "page:" + fileName
			data, err := json.Marshal(metadata)
			require.NoError(t, err)
			before.Metadata, before.FileName = types.JSON(data), fileName
			require.NoError(t, repo.UpdateKnowledge(context.Background(), before))
			before, err = repo.GetKnowledgeByID(context.Background(), 7, before.ID)
			require.NoError(t, err)
			metadata = after.GetMetadata()
			metadata[types.MetaKeyLegacyExternalID] = "page:" + fileName
			data, err = json.Marshal(metadata)
			require.NoError(t, err)
			after.Metadata, after.FileName = types.JSON(data), fileName
			require.NoError(t, repo.ReplaceKnowledge(context.Background(), before, after, nil))
		})
	}
}

func TestNotionCanonicalNamespaceStillRequiresBlockMetadata(t *testing.T) {
	for _, missing := range []string{"block", "page-and-block", "all-parent-metadata"} {
		t.Run(missing, func(t *testing.T) {
			_, repo, _, canonical := notionReplacementFixture(t)
			metadata := canonical.GetMetadata()
			delete(metadata, types.MetaKeyNotionBlockID)
			if missing != "block" {
				delete(metadata, types.MetaKeyNotionPageID)
			}
			if missing == "all-parent-metadata" {
				delete(metadata, "source_resource_id")
			}
			data, err := json.Marshal(metadata)
			require.NoError(t, err)
			canonical.Metadata = types.JSON(data)
			require.Error(t, repo.CreateKnowledge(context.Background(), canonical))
		})
	}
}
