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
	require.NoError(t, db.Exec("CREATE TABLE knowledge_base_content_clocks(knowledge_base_id TEXT PRIMARY KEY,changed_at DATETIME NOT NULL)").Error)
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
