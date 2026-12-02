package repository

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestAppendDocumentChunkConcurrentOrderingAndRollback(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "append.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	// Match the production SQLite writer pool (PostgreSQL uses the row lock).
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.Chunk{}))
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "doc", TenantID: 7, KnowledgeBaseID: "kb", ParseStatus: types.ParseStatusCompleted,
	}).Error)
	repo := NewChunkRepository(db)
	appender := repo.(interfaces.DocumentChunkAppender)
	// Existing parent/image rows still count towards the append position.
	require.NoError(t, repo.CreateChunks(context.Background(), []*types.Chunk{{
		ID: "parent", TenantID: 7, KnowledgeBaseID: "kb", KnowledgeID: "doc",
		ChunkIndex: 6, ChunkType: types.ChunkTypeParentText, Status: int(types.ChunkStatusIndexed),
	}}))
	const count = 8
	var wg sync.WaitGroup
	errors := make(chan error, count)
	for i := range count {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errors <- appender.AppendDocumentChunk(context.Background(), &types.Chunk{
				ID: fmt.Sprintf("manual-%d", i), TenantID: 7, KnowledgeBaseID: "kb", KnowledgeID: "doc",
				ChunkType: types.ChunkTypeText, Status: int(types.ChunkStatusIndexed), IsEnabled: true,
			})
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	var rows []*types.Chunk
	require.NoError(t, db.Where("chunk_type = ?", types.ChunkTypeText).Order("chunk_index").Find(&rows).Error)
	require.Len(t, rows, count)
	for i, row := range rows {
		require.Equal(t, 7+i, row.ChunkIndex)
		if i > 0 {
			require.Equal(t, rows[i-1].ID, row.PreChunkID)
		}
		if i+1 < len(rows) {
			require.Equal(t, rows[i+1].ID, row.NextChunkID)
		}
	}
	// A duplicate primary key fails insertion after updating the previous link;
	// that update must roll back with the row insertion.
	last := rows[len(rows)-1]
	require.Error(t, appender.AppendDocumentChunk(context.Background(), &types.Chunk{
		ID: rows[0].ID, TenantID: 7, KnowledgeBaseID: "kb", KnowledgeID: "doc",
		ChunkType: types.ChunkTypeText, Status: int(types.ChunkStatusIndexed),
	}))
	persisted, err := repo.GetChunkByID(context.Background(), 7, last.ID)
	require.NoError(t, err)
	require.Empty(t, persisted.NextChunkID)
	for _, tc := range []struct {
		doc, kb string
		tenant  uint64
	}{
		{doc: "missing", kb: "kb", tenant: 7}, {doc: "doc", kb: "wrong", tenant: 7}, {doc: "doc", kb: "kb", tenant: 8},
	} {
		require.ErrorIs(t, appender.AppendDocumentChunk(context.Background(), &types.Chunk{
			ID: "forbidden", KnowledgeID: tc.doc, KnowledgeBaseID: tc.kb, TenantID: tc.tenant,
		}), ErrChunkAppendConflict)
	}
	require.NoError(t, db.Model(&types.Knowledge{}).Where("id = ?", "doc").
		Update("parse_status", types.ParseStatusProcessing).Error)
	require.ErrorIs(t, appender.AppendDocumentChunk(context.Background(), &types.Chunk{
		ID: "late", TenantID: 7, KnowledgeBaseID: "kb", KnowledgeID: "doc",
	}), ErrChunkAppendConflict)
}
