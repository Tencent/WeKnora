package sqlite

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestEvaluationCorpusSQLiteCandidatesBeforeTopK(t *testing.T) {
	repo := newSQLiteRetrieverTestRepository(t)
	for _, statement := range []string{
		"CREATE TABLE knowledge_bases(id TEXT PRIMARY KEY,tenant_id INTEGER,type TEXT)",
		"CREATE TABLE evaluation_runs(tenant_id INTEGER,kb_id TEXT)",
		"CREATE TABLE feishu_private_kbs(kb_id TEXT,owner_id TEXT)",
		"INSERT INTO knowledge_bases VALUES('public',1,'document'),('private',1,'evaluation')",
	} {
		require.NoError(t, repo.db.Exec(statement).Error)
	}
	for _, kb := range []string{"public", "private"} {
		index := sqliteTestIndex(kb, kb, kb, "", true)
		index.Content = "needle"
		vector := []float32{1, 0}
		if kb == "public" {
			vector = []float32{0.8, 0.6}
		}
		saveSQLiteTestVector(t, repo, index, vector)
	}
	repo.db = types.EnablePrivateKBGuards(repo.db)
	for _, mode := range []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType} {
		t.Run(string(mode), func(t *testing.T) {
			if mode == types.KeywordsRetrieverType {
				var enabled int
				require.NoError(t, repo.db.Raw(
					"SELECT count(*) FROM pragma_module_list WHERE name='fts5'",
				).Scan(&enabled).Error)
				if enabled == 0 {
					t.Skip("FTS5 disabled; tagged isolation CI requires this case")
				}
			}
			results, err := repo.Retrieve(context.Background(), types.RetrieveParams{
				Query: "needle", Embedding: []float32{1, 0}, TopK: 1, RetrieverType: mode,
			})
			require.NoError(t, err)
			require.Len(t, results, 1)
			require.Len(t, results[0].Results, 1)
			require.Equal(t, "public", results[0].Results[0].KnowledgeBaseID)
		})
	}
}
