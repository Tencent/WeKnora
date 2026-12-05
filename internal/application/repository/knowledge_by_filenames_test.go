package repository

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListKnowledgeByFileNames(t *testing.T) {
	db := setupKnowledgeTestDB(t)
	repo := NewKnowledgeRepository(db)
	ctx := context.Background()
	now := time.Now()

	// The shared test DDL only mirrors a subset of the knowledges columns, so
	// rows are inserted with explicit columns like the other tests here.
	insertRow := func(id string, tenantID uint64, kbID, fileName string, createdAt time.Time) {
		require.NoError(t, db.Exec(`
			INSERT INTO knowledges
			  (id, tenant_id, knowledge_base_id, type, file_name, file_type, file_path, created_at)
			VALUES (?, ?, ?, 'file', ?, 'png', 'local://'||?, ?)
			`, id, tenantID, kbID, fileName, id, createdAt).Error)
	}
	insertRow("target", 1, "kb-a", "docs/images/pic.png", now)
	insertRow("other-file", 1, "kb-a", "docs/images/other.png", now.Add(time.Second))
	insertRow("other-kb", 1, "kb-b", "docs/images/pic.png", now.Add(2*time.Second))
	insertRow("other-tenant", 2, "kb-a", "docs/images/pic.png", now.Add(3*time.Second))

	got, err := repo.ListKnowledgeByFileNames(ctx, 1, "kb-a", []string{"docs/images/pic.png", "missing.png"})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "target", got[0].ID)

	empty, err := repo.ListKnowledgeByFileNames(ctx, 1, "kb-a", nil)
	require.NoError(t, err)
	assert.Empty(t, empty)
}
