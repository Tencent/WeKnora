package postgres

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	gormpostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/Tencent/WeKnora/internal/types"
)

// Regression for Tencent/WeKnora#7044: a keyword-only workspace has no
// vectors, and the postgres repository used to bind an empty halfvec for
// every row, failing the whole batch with "halfvec must have at least 1
// dimension" (SQLSTATE 22000). A real ParadeDB server is needed to catch
// that rejection, so the test is gated like the other integration tests.
func TestBatchSaveKeywordOnlyRowsAgainstParadeDB(t *testing.T) {
	dsn := os.Getenv("WEKNORA_RETRIEVER_TEST_PARADEDB_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_RETRIEVER_TEST_PARADEDB_DSN to a disposable database with pg_search installed")
	}
	db, err := gorm.Open(gormpostgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	tx := db.Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { require.NoError(t, tx.Rollback().Error) })
	require.NoError(t, tx.Exec(`CREATE SCHEMA keyword_only_save_test`).Error)
	require.NoError(t, tx.Exec(`SET LOCAL search_path = keyword_only_save_test, public`).Error)
	require.NoError(t, tx.Exec(`CREATE TABLE embeddings (
		id SERIAL PRIMARY KEY,
		created_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
		source_id VARCHAR(64) NOT NULL,
		source_type INTEGER NOT NULL,
		chunk_id VARCHAR(64),
		knowledge_id VARCHAR(64),
		knowledge_base_id VARCHAR(64),
		tag_id VARCHAR(64),
		content TEXT,
		dimension INTEGER NOT NULL,
		embedding halfvec,
		is_enabled BOOLEAN DEFAULT TRUE
	)`).Error)
	require.NoError(t, tx.Exec(
		`CREATE UNIQUE INDEX embeddings_unique_source ON embeddings(source_id, source_type)`).Error)
	require.NoError(t, tx.Exec(`CREATE INDEX embeddings_search_idx ON embeddings USING bm25
		(id, knowledge_base_id, content, knowledge_id, chunk_id)
		WITH (key_field = 'id', text_fields = '{"content":{"tokenizer":{"type":"chinese_lindera"}}}')`).Error)
	require.NoError(t, tx.Exec(`CREATE TABLE chunks (id VARCHAR(64) PRIMARY KEY, deleted_at TIMESTAMPTZ)`).Error)
	require.NoError(t, tx.Exec(`INSERT INTO chunks (id) VALUES ('c1'), ('c2')`).Error)

	repo := NewPostgresRetrieveEngineRepository(tx).(*pgRepository)
	// The test transaction cannot host background DDL; keep the scheduler quiet.
	repo.buildHNSWIndex = func(int) {}

	// The hybrid indexer passes no embedding params for keyword-only
	// retriever types; this call failed the whole batch before the fix.
	err = repo.BatchSave(context.Background(), []*types.IndexInfo{
		{
			SourceID: "c1", ChunkID: "c1", KnowledgeID: "k1", KnowledgeBaseID: "kb-ko",
			Content: "ubuntu installation guide", IsEnabled: true,
		},
		{
			SourceID: "c2", ChunkID: "c2", KnowledgeID: "k1", KnowledgeBaseID: "kb-ko",
			Content: "postgres notes", IsEnabled: true,
		},
	}, nil)
	require.NoError(t, err)

	var stored struct {
		Dimension int
		Embedding *string
	}
	require.NoError(t, tx.Raw(
		`SELECT dimension, embedding::text AS embedding FROM embeddings WHERE source_id = 'c1'`,
	).Scan(&stored).Error)
	require.Equal(t, 0, stored.Dimension)
	require.Nil(t, stored.Embedding, "a keyword-only row must store NULL, not an empty halfvec")

	// Keyword retrieval sees the stored rows.
	results, err := repo.KeywordsRetrieve(context.Background(), types.RetrieveParams{
		Query: "ubuntu", TopK: 5, KnowledgeBaseIDs: []string{"kb-ko"},
	})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.NotEmpty(t, results[0].Results)
	require.Equal(t, "c1", results[0].Results[0].SourceID)

	// Vector retrieval filters on dimension, so the NULL rows never surface.
	vectorResults, err := repo.VectorRetrieve(context.Background(), types.RetrieveParams{
		RetrieverType:    types.VectorRetrieverType,
		Embedding:        make([]float32, 4),
		Threshold:        0,
		TopK:             5,
		KnowledgeBaseIDs: []string{"kb-ko"},
	})
	require.NoError(t, err)
	require.Len(t, vectorResults, 1)
	require.Empty(t, vectorResults[0].Results)

	// Copying the keyword-only rows to another knowledge base round-trips the
	// NULL embedding through a full-row scan.
	err = repo.CopyIndices(context.Background(),
		"kb-ko",
		map[string]string{"k1": "k2"},
		map[string]string{"c1": "c3", "c2": "c4"},
		"kb-copy", 0, "")
	require.NoError(t, err)
	var copied struct {
		Count     int
		NullEmbed int
	}
	require.NoError(t, tx.Raw(
		`SELECT count(*) AS count, count(*) FILTER (WHERE embedding IS NULL) AS null_embed
		 FROM embeddings WHERE knowledge_base_id = 'kb-copy'`,
	).Scan(&copied).Error)
	require.Equal(t, 2, copied.Count)
	require.Equal(t, 2, copied.NullEmbed)
}
