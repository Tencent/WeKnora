package repository

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestKnowledgeWebpageSnapshotFollowsDocumentAndClearsOnDeletion(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE knowledges (
		id TEXT PRIMARY KEY, tenant_id INTEGER, knowledge_base_id TEXT, type TEXT,
		source TEXT, parse_status TEXT, deleted_at DATETIME
	)`).Error)
	schema, err := os.ReadFile("../../../migrations/sqlite/000059_knowledge_webpage_snapshots.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(schema)).Error)

	doc := &types.Knowledge{ID: "doc", TenantID: 1, KnowledgeBaseID: "old", Source: "https://example.org/article"}
	require.NoError(t, db.Exec(`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, type, source, parse_status)
		VALUES (?, ?, ?, 'url', ?, 'processing')`, doc.ID, doc.TenantID, doc.KnowledgeBaseID, doc.Source).Error)
	repo := NewKnowledgeRepository(db)
	latest := &types.KnowledgeWebpageSnapshot{
		KnowledgeID: doc.ID, SourceURL: doc.Source, Attempt: 2, Markdown: "# 已收录正文", CapturedAt: time.Now(),
	}
	require.NoError(t, repo.SaveKnowledgeWebpageSnapshot(ctx, doc, latest))
	expired := *latest
	expired.Attempt, expired.Markdown = 1, "过期任务的正文"
	require.NoError(t, repo.SaveKnowledgeWebpageSnapshot(ctx, doc, &expired))
	read, err := repo.GetKnowledgeWebpageSnapshot(ctx, doc)
	require.NoError(t, err)
	require.NotNil(t, read)
	require.Equal(t, latest.Markdown, read.Markdown)

	require.NoError(t, db.Exec("UPDATE knowledges SET knowledge_base_id = ? WHERE id = ?", "new", doc.ID).Error)
	read, err = repo.GetKnowledgeWebpageSnapshot(ctx, doc)
	require.NoError(t, err)
	require.Nil(t, read)
	doc.KnowledgeBaseID = "new"
	read, err = repo.GetKnowledgeWebpageSnapshot(ctx, doc)
	require.NoError(t, err)
	require.NotNil(t, read)
	require.Equal(t, latest.Markdown, read.Markdown)

	require.NoError(t, repo.DeleteKnowledge(ctx, doc.TenantID, doc.ID))
	require.NoError(t, repo.SaveKnowledgeWebpageSnapshot(ctx, doc, latest))
	var count int64
	require.NoError(t, db.Model(&types.KnowledgeWebpageSnapshot{}).Count(&count).Error)
	require.Zero(t, count)
}
