package service

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	pgretriever "github.com/Tencent/WeKnora/internal/application/repository/retriever/postgres"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// This test writes only to a dedicated disposable database, never a business DB.
func TestUpstreamV091PostgresRetrievalEligibility(t *testing.T) {
	dsn := os.Getenv("WEKNORA_UPSTREAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("WEKNORA_UPSTREAM_TEST_POSTGRES_DSN is required for real ParadeDB acceptance")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	var database string
	require.NoError(t, db.Raw("SELECT current_database()").Scan(&database).Error)
	require.Equal(t, "upstream_v091", database, "refuse writes to a business database")
	require.NoError(t, db.Exec("CREATE EXTENSION IF NOT EXISTS vector").Error)
	require.NoError(t, db.Exec("CREATE EXTENSION IF NOT EXISTS pg_search").Error)
	schema := fmt.Sprintf("upstream_v091_%d", time.Now().UnixNano())
	require.NoError(t, db.Exec("CREATE SCHEMA "+schema).Error)
	require.NoError(t, db.Exec("SET search_path TO "+schema+", public").Error)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.Chunk{}))
	require.NoError(t, db.Exec(`CREATE TABLE embeddings (
 id BIGSERIAL PRIMARY KEY, created_at timestamptz, updated_at timestamptz,
 source_id text NOT NULL, source_type integer NOT NULL, chunk_id text, knowledge_id text,
 knowledge_base_id text, tag_id text, content text NOT NULL, dimension integer NOT NULL,
 embedding halfvec NOT NULL, is_enabled boolean, UNIQUE(source_id,source_type))`).Error)
	ctx := newSharedAccessContext()
	engine := pgretriever.NewPostgresRetrieveEngineRepository(db)
	for _, name := range []string{"cancelled", "disabled", "ready", "foreign"} {
		knowledge := &types.Knowledge{
			ID: name, TenantID: 1, KnowledgeBaseID: "kb", Type: "file",
			ParseStatus: types.ParseStatusCompleted, EnableStatus: "enabled",
		}
		if name == "cancelled" {
			knowledge.ParseStatus = types.ParseStatusCancelled
		}
		if name == "disabled" {
			knowledge.EnableStatus = "disabled"
		}
		if name == "foreign" {
			knowledge.TenantID, knowledge.KnowledgeBaseID = 2, "foreign-kb"
		}
		require.NoError(t, db.Create(knowledge).Error)
		chunk := &types.Chunk{
			ID: name + "-chunk", KnowledgeID: name, TenantID: knowledge.TenantID,
			KnowledgeBaseID: knowledge.KnowledgeBaseID, Content: "ERRUPSTREAM evidence " + name,
			ChunkType: types.ChunkTypeText, IsEnabled: true,
		}
		require.NoError(t, db.Create(chunk).Error)
		require.NoError(t, engine.Save(ctx, &types.IndexInfo{
			SourceID: chunk.ID, ChunkID: chunk.ID, KnowledgeID: name, KnowledgeBaseID: chunk.KnowledgeBaseID,
			SourceType: types.ChunkSourceType, Content: chunk.Content, IsEnabled: true,
		}, map[string]any{"embedding": map[string][]float32{chunk.ID: {1, 0, 0}}}))
	}
	require.NoError(t, db.Exec(`CREATE INDEX eligibility_bm25 ON embeddings
 USING bm25(id,content,knowledge_base_id,knowledge_id,chunk_id) WITH(key_field='id')`).Error)
	search := &knowledgeBaseService{
		kgRepo: repository.NewKnowledgeRepository(db), chunkRepo: repository.NewChunkRepository(db),
	}
	var combined []*types.RetrieveResult
	for _, mode := range []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType} {
		retrieved, err := engine.Retrieve(ctx, types.RetrieveParams{
			Query: "ERRUPSTREAM", Embedding: []float32{1, 0, 0}, TopK: 20,
			RetrieverType: mode, KnowledgeBaseIDs: []string{"kb", "foreign-kb"},
		})
		require.NoError(t, err)
		require.NotEmpty(t, retrieved)
		var candidates []*types.IndexWithScore
		for _, list := range retrieved {
			candidates = append(candidates, list.Results...)
		}
		require.Len(t, candidates, 4, "fixture must exercise stale and unauthorized index hits")
		results, err := search.processSearchResults(ctx, candidates, 1, true)
		require.NoError(t, err)
		require.Len(t, results, 1)
		require.Equal(t, "ready-chunk", results[0].ID)
		combined = append(combined, retrieved...)
	}
	vectors, keywords := classifyRetrievalResults(ctx, combined)
	results, err := search.processSearchResults(ctx, fuseOrDeduplicate(ctx, vectors, keywords, nil), 1, false)
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, "ready-chunk", results[0].ID)
	t.Run("parent_slots_after_real_retrieval", func(t *testing.T) {
		scores := map[string]float64{"slot-a": .99, "slot-b": .98, "slot-c": .8}
		for i, id := range []string{"slot-a", "slot-b", "slot-c"} {
			parent := "parent-one"
			if id == "slot-c" {
				parent = "parent-two"
			}
			chunk := &types.Chunk{
				ID: id, KnowledgeID: "ready", KnowledgeBaseID: "kb", TenantID: 1,
				Content: "PARENTSLOTS " + id, ParentChunkID: parent,
				ChunkType: types.ChunkTypeText, IsEnabled: true,
				SourceLocators: types.SourceLocators{{Type: types.SourceLocatorPDF, Page: i + 1}},
			}
			require.NoError(t, db.Create(chunk).Error)
			require.NoError(t, engine.Save(ctx, &types.IndexInfo{
				SourceID: id, ChunkID: id, KnowledgeID: "ready", KnowledgeBaseID: "kb",
				SourceType: types.ChunkSourceType, Content: chunk.Content, IsEnabled: true,
			}, map[string]any{"embedding": map[string][]float32{id: {1, 0, 0}}}))
		}
		for _, mode := range []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType} {
			retrieved, err := engine.Retrieve(ctx, types.RetrieveParams{
				Query: "PARENTSLOTS", Embedding: []float32{1, 0, 0}, TopK: 20,
				RetrieverType: mode, KnowledgeBaseIDs: []string{"kb"},
			})
			require.NoError(t, err)
			byID := make(map[string]*types.IndexWithScore)
			for _, list := range retrieved {
				for _, row := range list.Results {
					if score, ok := scores[row.ChunkID]; ok {
						row.Score = score // Controlled ranking; not a live model quality claim.
						byID[row.ChunkID] = row
					}
				}
			}
			require.Len(t, byID, 3)
			pool := []*types.IndexWithScore{byID["slot-a"], byID["slot-b"], byID["slot-c"]}
			rows, err := search.processSearchResults(ctx, pool, 3, true)
			require.NoError(t, err)
			require.Len(t, rows, 3)
			require.Equal(t, rows[0].ParentChunkID, rows[1].ParentChunkID,
				"baseline top-2 spends both slots on one parent")
			grouped, err := search.processSearchResultsSelected(ctx, pool, 2, true, nil, aggregateParentSlots)
			require.NoError(t, err)
			require.Len(t, grouped, 2)
			require.Equal(t, "slot-a", grouped[0].ID)
			require.Equal(t, "slot-c", grouped[1].ID)
			require.Equal(t, []string{"slot-b"}, grouped[0].SubChunkID)
			require.Equal(t, 1, grouped[0].SourceLocators[0].Page)
		}
		t.Log("controlled fixture: unique parents at top-2 increased from 1 to 2; " +
			"keyword and vector source locators retained")
	})
}
