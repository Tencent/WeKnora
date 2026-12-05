package repository

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestKnowledgeBaseCountsScopesAndStatuses(t *testing.T) {
	db := setupKBTestDB(t)
	require.NoError(t, db.Exec(`CREATE TABLE knowledges (
 id TEXT,tenant_id INTEGER,knowledge_base_id TEXT,parse_status TEXT,deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE chunks (
 id TEXT,tenant_id INTEGER,knowledge_base_id TEXT,deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases
 (id,name,tenant_id,type,embedding_model_id,summary_model_id) VALUES
 ('doc','doc',7,'document','',''),('faq','faq',7,'faq','','')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO knowledges VALUES
 ('a',7,'doc','completed',NULL),('b',7,'doc','pending',NULL),('c',7,'doc','processing',NULL),
 ('d',7,'doc','deleting',NULL),('e',7,'doc','pending',CURRENT_TIMESTAMP),
 ('f',8,'doc','pending',NULL),('g',7,'outside','pending',NULL),('h',7,'faq','completed',NULL)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO chunks VALUES
 ('a',7,'faq',NULL),('b',7,'faq',NULL),('c',7,'faq',CURRENT_TIMESTAMP),('d',8,'faq',NULL),('e',7,'doc',NULL)`).Error)
	repo := NewKnowledgeBaseRepository(db)
	queries := 0
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("count_test",
		func(tx *gorm.DB) { queries++ }))
	counts, err := repo.GetKnowledgeBaseCounts(t.Context(), 7, []string{"doc", "faq", "empty"}, []string{"faq"})
	require.NoError(t, err)
	require.EqualValues(t, 3, counts["doc"].KnowledgeCount)
	require.EqualValues(t, 2, counts["doc"].ProcessingCount)
	require.EqualValues(t, 2, counts["faq"].ChunkCount)
	require.Zero(t, counts["doc"].ChunkCount)
	require.NotContains(t, counts, "outside")
	require.Equal(t, 2, queries)
	queries = 0
	empty, err := repo.GetKnowledgeBaseCounts(t.Context(), 7, nil, nil)
	require.NoError(t, err)
	require.Empty(t, empty)
	require.Zero(t, queries)
}

func TestKnowledgeBaseCountsBatchesIDs(t *testing.T) {
	db := setupKBTestDB(t)
	require.NoError(t, db.Exec(`CREATE TABLE knowledges (
 id TEXT, tenant_id INTEGER, knowledge_base_id TEXT, parse_status TEXT, deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE chunks (
 id TEXT, tenant_id INTEGER, knowledge_base_id TEXT, deleted_at DATETIME)`).Error)
	ids := make([]string, 501)
	for i := range ids {
		ids[i] = fmt.Sprintf("kb-%d", i)
	}
	require.NoError(t, db.Exec(`INSERT INTO knowledges VALUES ('a',7,'kb-500','pending',NULL)`).Error)
	queries := 0
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("count_batches",

		func(tx *gorm.DB) { queries++ }))
	counts, err := NewKnowledgeBaseRepository(db).GetKnowledgeBaseCounts(t.Context(), 7, ids, nil)
	require.NoError(t, err)
	require.EqualValues(t, 1, counts["kb-500"].KnowledgeCount)
	require.EqualValues(t, 1, counts["kb-500"].ProcessingCount)
	require.Equal(t, 2, queries)
}

func TestKnowledgeBaseCountsReturnsDatabaseError(t *testing.T) {
	db := setupKBTestDB(t)
	_, err := NewKnowledgeBaseRepository(db).GetKnowledgeBaseCounts(t.Context(), 7, []string{"doc"}, nil)
	require.Error(t, err)
}

func TestKnowledgeBaseCountsDocumentOnlySkipsChunks(t *testing.T) {
	db := setupKBTestDB(t)
	// No chunks table exists. Document statistics must not access it.
	require.NoError(t, db.Exec(`CREATE TABLE knowledges (
  id TEXT,tenant_id INTEGER,knowledge_base_id TEXT,parse_status TEXT,deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO knowledges VALUES ('a',7,'doc','pending',NULL)`).Error)
	counts, err := NewKnowledgeBaseRepository(db).GetKnowledgeBaseCounts(t.Context(), 7, []string{"doc"}, nil)
	require.NoError(t, err)
	require.EqualValues(t, 1, counts["doc"].KnowledgeCount)
	require.EqualValues(t, 1, counts["doc"].ProcessingCount)
}
