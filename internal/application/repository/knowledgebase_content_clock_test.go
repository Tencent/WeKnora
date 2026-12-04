package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestContentClockProjectionDoesNotChangeSignedRows(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}))
	require.False(t, db.Migrator().HasColumn("knowledge_bases", "content_updated_at"))
	require.NoError(t, db.Exec(`CREATE TABLE knowledge_base_content_clocks(
		knowledge_base_id TEXT PRIMARY KEY,changed_at DATETIME NOT NULL)`).Error)
	for _, id := range []string{"a", "b"} {
		require.NoError(t, db.Create(&types.KnowledgeBase{ID: id, TenantID: 1, Name: id}).Error)
	}
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, db.Exec("INSERT INTO knowledge_base_content_clocks VALUES(?,?)", "a", now).Error)
	repo := NewKnowledgeBaseRepository(db)
	rows, err := repo.GetKnowledgeBaseByIDs(context.Background(), []string{"a", "b"})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	var timed *types.KnowledgeBase
	for _, row := range rows {
		if row.ID == "a" {
			timed = row
			require.NotNil(t, row.ContentUpdatedAt)
			require.True(t, now.Equal(*row.ContentUpdatedAt))
		} else {
			require.Nil(t, row.ContentUpdatedAt)
		}
	}
	wrong := now.Add(time.Hour)
	timed.ContentUpdatedAt = &wrong
	require.NoError(t, db.Save(timed).Error)
	actual, err := repo.GetKnowledgeBaseByID(context.Background(), "a")
	require.NoError(t, err)
	require.True(t, now.Equal(*actual.ContentUpdatedAt))
	metadata, err := repo.GetKnowledgeBaseByID(types.WithLegacyKBAdminMetadata(context.Background(), "a"), "a")
	require.NoError(t, err)
	require.Nil(t, metadata.ContentUpdatedAt)
}

func TestContentClockHistoricalAdditionFallback(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}))
	require.NoError(t, db.Exec(`CREATE TABLE knowledges(id TEXT PRIMARY KEY,
		knowledge_base_id TEXT, tenant_id INTEGER, channel TEXT, created_at DATETIME, deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE knowledge_base_content_clocks(
		knowledge_base_id TEXT PRIMARY KEY,changed_at DATETIME NOT NULL)`).Error)
	for _, id := range []string{"historical", "empty", "other"} {
		require.NoError(t, db.Create(&types.KnowledgeBase{ID: id, TenantID: 1, Name: id}).Error)
	}
	old := time.Date(2026, 10, 25, 14, 40, 0, 0, time.UTC)
	latest := old.Add(48 * time.Hour)
	future := latest.Add(24 * time.Hour)
	for _, row := range []struct {
		id, kb, channel string
		tenant          uint64
		at              time.Time
		deleted         *time.Time
	}{
		{"old", "historical", "web", 1, old, nil},
		{"latest", "historical", "web", 1, latest, nil},
		{"deleted", "historical", "web", 1, future, &future},
		{"foreign", "historical", "web", 2, future, nil},
		{"staged", "historical", "feishu_personal", 1, future, nil},
		{"other", "other", "web", 1, future, nil},
	} {
		require.NoError(t, db.Exec(`INSERT INTO knowledges VALUES(?,?,?,?,?,?)`,
			row.id, row.kb, row.tenant, row.channel, row.at, row.deleted).Error)
	}
	repo := NewKnowledgeBaseRepository(db)
	kb, err := repo.GetKnowledgeBaseByID(context.Background(), "historical")
	require.NoError(t, err)
	require.NotNil(t, kb.ContentUpdatedAt)
	require.True(t, latest.Equal(*kb.ContentUpdatedAt))
	require.Equal(t, "document_added", kb.ContentUpdatedAtSource)
	// Historical personal entries count only after a committed publication
	// baseline exists; the earlier staging timestamp alone is insufficient.
	require.NoError(t, db.Exec(`CREATE TABLE knowledge_content_clocks(
		entry_id TEXT PRIMARY KEY, removed BOOLEAN)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO knowledge_content_clocks VALUES('personal:staged', false)`).Error)
	publishedRepo := NewKnowledgeBaseRepository(db)
	published, err := publishedRepo.GetKnowledgeBaseByID(context.Background(), "historical")
	require.NoError(t, err)
	require.True(t, future.Equal(*published.ContentUpdatedAt))
	require.Equal(t, "document_added", published.ContentUpdatedAtSource)
	require.NoError(t, db.Exec(`UPDATE knowledge_content_clocks SET removed=true`).Error)
	published, err = publishedRepo.GetKnowledgeBaseByID(context.Background(), "historical")
	require.NoError(t, err)
	require.True(t, latest.Equal(*published.ContentUpdatedAt))
	empty, err := repo.GetKnowledgeBaseByID(context.Background(), "empty")
	require.NoError(t, err)
	require.Nil(t, empty.ContentUpdatedAt)
	require.NoError(t, db.Exec(`INSERT INTO knowledge_base_content_clocks VALUES(?,?)`, "historical", future).Error)
	kb, err = repo.GetKnowledgeBaseByID(context.Background(), "historical")
	require.NoError(t, err)
	require.True(t, future.Equal(*kb.ContentUpdatedAt))
	require.Equal(t, "content_change", kb.ContentUpdatedAtSource)
	metadataCtx := types.WithLegacyKBAdminMetadata(context.Background(), "historical")
	metadata, err := repo.GetKnowledgeBaseByID(metadataCtx, "historical")
	require.NoError(t, err)
	require.Nil(t, metadata.ContentUpdatedAt)
	require.Nil(t, metadata.LatestDocumentAddedAt)
	require.Empty(t, metadata.ContentUpdatedAtSource)
}
