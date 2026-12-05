package postgres

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/testutil/feishulegacy"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestEvaluationCorpusNativeCandidatesBeforeTopK(t *testing.T) {
	db, err := gorm.Open(postgres.Open(feishulegacy.PrivateDSN(t)), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	for _, statement := range []string{
		"CREATE EXTENSION IF NOT EXISTS vector",
		"CREATE TABLE knowledge_bases(id text PRIMARY KEY,tenant_id bigint,type text)",
		"CREATE TABLE evaluation_runs(tenant_id bigint,kb_id text)",
		"CREATE TABLE feishu_private_kbs(kb_id text,owner_id text)",
		`CREATE TABLE embeddings(id bigint PRIMARY KEY, content text,source_id text,source_type integer,
 chunk_id text,knowledge_id text,knowledge_base_id text,tag_id text,
 dimension integer,embedding halfvec(2),is_enabled boolean)`,
		"INSERT INTO knowledge_bases VALUES('public',1,'document'),('new',1,'evaluation'),('retained',1,'document')",
		"INSERT INTO evaluation_runs VALUES(1,'retained')",
		`INSERT INTO embeddings VALUES
 (1,'needle','public',1,'public','public','public','',2,'[0.8,0.6]',true),
 (2,repeat('needle ',20),'new',1,'new','new','new','',2,'[1,0]',true),
 (3,repeat('needle ',20),'retained',1,'retained','retained','retained','',2,'[1,0]',true)`,
		"CREATE INDEX evaluation_corpus_bm25 ON embeddings USING bm25(id,content) WITH(key_field='id')",
	} {
		require.NoError(t, db.Exec(statement).Error)
	}
	db = types.EnablePrivateKBGuards(db)
	repo := &pgRepository{db: db}
	for _, mode := range []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType} {
		t.Run(string(mode), func(t *testing.T) {
			params := types.RetrieveParams{Query: "needle", Embedding: []float32{1, 0}, TopK: 1, RetrieverType: mode}
			var results []*types.RetrieveResult
			var err error
			if mode == types.KeywordsRetrieverType {
				results, err = repo.keywordsRetrieve(context.Background(), params)
			} else {
				results, err = repo.vectorRetrieve(context.Background(), params)
			}
			require.NoError(t, err)
			require.Len(t, results, 1)
			require.Len(t, results[0].Results, 1, "isolated candidates cannot consume ordinary top-K")
			require.Equal(t, "public", results[0].Results[0].KnowledgeBaseID,
				"evaluation text must be excluded before native ranking and LIMIT")
		})
	}
}
