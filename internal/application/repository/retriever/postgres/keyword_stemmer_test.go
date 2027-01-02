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

// Word stems only exist in a real BM25 index.
func TestKeywordsRetrieveUsesStemFieldWhenIndexed(t *testing.T) {
	dsn := os.Getenv("WEKNORA_RETRIEVER_TEST_PARADEDB_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_RETRIEVER_TEST_PARADEDB_DSN to a disposable database with pg_search installed")
	}
	db, err := gorm.Open(gormpostgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	tx := db.Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { require.NoError(t, tx.Rollback().Error) })

	exec := func(sql string, args ...any) {
		t.Helper()
		require.NoError(t, tx.Exec(sql, args...).Error)
	}
	exec(`CREATE SCHEMA keyword_stemmer_test`)
	exec(`SET LOCAL search_path = keyword_stemmer_test, public`)
	exec(`CREATE TABLE embeddings (id SERIAL PRIMARY KEY, source_id VARCHAR(64), source_type INTEGER,
		chunk_id VARCHAR(64), knowledge_id VARCHAR(64), knowledge_base_id VARCHAR(64), tag_id VARCHAR(64),
		content TEXT, is_enabled BOOLEAN)`)
	exec(`CREATE TABLE chunks (id VARCHAR(64) PRIMARY KEY, deleted_at TIMESTAMPTZ)`)
	for id, content := range map[string]string{
		"singular": "restore a database backup", "plural": "list all backups",
		"zh": "知识库检索系统支持混合检索", "mixed": "使用 backup 恢复知识库",
	} {
		exec(`INSERT INTO embeddings (source_id, source_type, chunk_id, knowledge_base_id, content, is_enabled)
			VALUES (?, 0, ?, 'kb', ?, true)`, id, id, content)
		exec(`INSERT INTO chunks (id) VALUES (?)`, id)
	}
	// Each call stands for an app instance that meets the index as it is.
	search := func(query string) (ids []string) {
		t.Helper()
		res, err := (&pgRepository{db: tx}).KeywordsRetrieve(context.Background(),
			types.RetrieveParams{Query: query, TopK: 10, KnowledgeBaseIDs: []string{"kb"}})
		require.NoError(t, err)
		require.Len(t, res, 1)
		for _, hit := range res[0].Results {
			ids = append(ids, hit.ChunkID)
		}
		return ids
	}
	index := func(extra string) {
		t.Helper()
		exec(`DROP INDEX IF EXISTS embeddings_search_idx`)
		exec(`CREATE INDEX embeddings_search_idx ON embeddings
			USING bm25 (id, knowledge_base_id, content, knowledge_id, chunk_id)
			WITH (key_field = 'id', text_fields = '{"content":{"tokenizer":{"type":"chinese_lindera"}}` + extra + `}')`)
	}

	index("")
	require.ElementsMatch(t, []string{"singular", "mixed"}, search("backup"), "shipped index")
	require.ElementsMatch(t, []string{"plural"}, search("backups"), "shipped index")
	chinese, mixed := search("检索"), search("backup 知识库")
	require.Equal(t, []string{"zh"}, chinese)

	index(`,"content_stem":{"column":"content","tokenizer":{"type":"default","stemmer":"English"}}`)
	for _, query := range []string{"backup", "backups"} {
		require.ElementsMatch(t, []string{"singular", "plural", "mixed"}, search(query), query)
	}
	require.Equal(t, chinese, search("检索"), "Chinese queries keep their tokenizer")
	require.Equal(t, mixed, search("backup 知识库"), "mixed queries keep the Chinese tokenizer")
}
