package retriever

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	pgretriever "github.com/Tencent/WeKnora/internal/application/repository/retriever/postgres"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type postgresWindowEmbedder struct {
	embedding.Embedder
	db    *gorm.DB
	count int64
	sizes []int
}

func (e *postgresWindowEmbedder) BatchEmbedWithPool(
	_ context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	var saved int64
	if err := e.db.Table("embeddings").Count(&saved).Error; err != nil {
		return nil, err
	}
	if saved != e.count || len(texts) > 200 {
		return nil, fmt.Errorf("window not bounded or previous writes incomplete: saved=%d expected=%d", saved, e.count)
	}
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		n, err := strconv.Atoi(text)
		if err != nil {
			return nil, err
		}
		vectors[i] = []float32{float32(n + 1), 1, 0}
	}
	e.sizes = append(e.sizes, len(texts))
	e.count += int64(len(texts))
	return vectors, nil
}

func TestIndexWindowsPostgres(t *testing.T) {
	dsn := os.Getenv("WEKNORA_UPSTREAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("WEKNORA_UPSTREAM_TEST_POSTGRES_DSN required for isolated real PostgreSQL acceptance")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	var database string
	require.NoError(t, db.Raw("SELECT current_database()").Scan(&database).Error)
	require.Equal(t, "upstream_v091", database, "refuse fixture writes to a business database")
	require.NoError(t, db.Exec("CREATE EXTENSION IF NOT EXISTS vector").Error)
	schema := fmt.Sprintf("index_windows_%d", time.Now().UnixNano())
	require.NoError(t, db.Exec("CREATE SCHEMA "+schema).Error)
	require.NoError(t, db.Exec("SET search_path TO "+schema+", public").Error)
	require.NoError(t, db.Exec(`CREATE TABLE embeddings (
 id BIGSERIAL PRIMARY KEY, created_at timestamptz, updated_at timestamptz,
 source_id text NOT NULL, source_type integer NOT NULL, chunk_id text, knowledge_id text,
 knowledge_base_id text, tag_id text, content text NOT NULL, dimension integer NOT NULL,
 embedding halfvec NOT NULL, is_enabled boolean, UNIQUE(source_id,source_type))`).Error)
	engine := pgretriever.NewPostgresRetrieveEngineRepository(db)
	indexer := &KeywordsVectorHybridRetrieveEngineService{indexRepository: engine}
	model := &postgresWindowEmbedder{db: db}
	rows := make([]*types.IndexInfo, 601)
	for i := range rows {
		id := fmt.Sprintf("row-%d", i)
		rows[i] = &types.IndexInfo{
			SourceID: id, ChunkID: id, KnowledgeID: "window-document", KnowledgeBaseID: "window-kb",
			SourceType: types.ChunkSourceType, Content: strconv.Itoa(i), IsEnabled: true,
		}
	}
	require.NoError(t, indexer.BatchIndex(context.Background(), model, rows,
		[]types.RetrieverType{types.VectorRetrieverType}))
	require.Equal(t, []int{200, 200, 200, 1}, model.sizes)
	var count int64
	require.NoError(t, db.Table("embeddings").Count(&count).Error)
	require.EqualValues(t, len(rows), count)
	results, err := engine.Retrieve(context.Background(), types.RetrieveParams{
		RetrieverType: types.VectorRetrieverType, Embedding: []float32{1, 1, 0},
		KnowledgeBaseIDs: []string{"window-kb"}, TopK: 1,
	})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Len(t, results[0].Results, 1)
	require.Equal(t, "row-0", results[0].Results[0].SourceID)
}
