package postgres

import (
	"context"
	"database/sql/driver"
	"os"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestKeywordEmbeddingParameterIsSQLNull(t *testing.T) {
	row := toDBVectorEmbedding(&types.IndexInfo{SourceID: "keyword", Content: "00123 | rate 12.50%"}, nil)
	value, err := driver.DefaultParameterConverter.ConvertValue(row.Embedding)
	require.NoError(t, err)
	require.Nil(t, value, "keyword-only rows use SQL NULL, never an empty or fabricated vector")
	require.Zero(t, row.Dimension)
}

func TestKeywordWithoutVectorPostgres(t *testing.T) {
	if os.Getenv("SYNC_EXECUTION_POSTGRES_DSN") == "" && os.Getenv("REQUIRE_SYNC_EXECUTION_POSTGRES") != "1" {
		t.Skip("isolated PostgreSQL required")
	}
	cases := []string{
		"save_keyword", "batch_keyword", "valid_vector", "missing_vector", "empty_vector", "wrong_type",
	}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			db := syncdb.Open(t, "postgres")
			var database string
			require.NoError(t, db.Raw("SELECT current_database()").Scan(&database).Error)
			require.Equal(t, "weknora_evaluation_dataset_test", database, "refuse business database writes")
			// Formal000002 makes halfvec nullable. Keep the current writer columns;
			// never fill a keyword-only row with a dummy vector to satisfy a fixture.
			require.NoError(t, db.Exec(`CREATE TABLE embeddings (
 id bigserial PRIMARY KEY, created_at timestamptz, updated_at timestamptz,
 source_id text NOT NULL, source_type integer NOT NULL, chunk_id text, knowledge_id text,
 knowledge_base_id text, tag_id text, content text NOT NULL, dimension integer NOT NULL,
 embedding public.halfvec, is_enabled boolean, UNIQUE(source_id,source_type))`).Error)
			var creates atomic.Int64
			callback := db.Callback().Create().Before("gorm:create")
			require.NoError(t, callback.Register("count_vector_writes", func(*gorm.DB) {
				creates.Add(1)
			}))
			repository := NewPostgresRetrieveEngineRepository(db)
			rows := []*types.IndexInfo{
				{SourceID: "one", SourceType: types.ChunkSourceType, Content: "00123 | rate 12.50%", IsEnabled: true},
				{SourceID: "two", SourceType: types.ChunkSourceType, Content: "00123 | rate 12.50%", IsEnabled: true},
			}
			var params map[string]any
			switch name {
			case "valid_vector":
				params = map[string]any{"embedding": map[string][]float32{"one": {1, 0, 0}, "two": {0, 1, 0}}}
			case "missing_vector":
				params = map[string]any{"embedding": map[string][]float32{"one": {1, 0, 0}}}
			case "empty_vector":
				params = map[string]any{"embedding": map[string][]float32{"one": {}, "two": {}}}
			case "wrong_type":
				params = map[string]any{"embedding": "not a vector map"}
			}
			var err error
			if name == "save_keyword" {
				rows = rows[:1]
				err = repository.Save(context.Background(), rows[0], params)
			} else {
				err = repository.BatchSave(context.Background(), rows, params)
			}
			if name == "missing_vector" || name == "empty_vector" || name == "wrong_type" {
				require.Error(t, err)
				require.Zero(t, creates.Load(), "malformed supplied vectors fail before a SQL write")
				var count int64
				require.NoError(t, db.Table("embeddings").Count(&count).Error)
				require.Zero(t, count)
				return
			}
			require.NoError(t, err)
			var count int64
			require.NoError(t, db.Table("embeddings").Count(&count).Error)
			require.EqualValues(t, len(rows), count, "retain identical text with different source identities")
			query := "embedding IS NULL AND dimension=0"
			if name == "valid_vector" {
				query = "embedding IS NOT NULL AND dimension=3"
			}
			require.NoError(t, db.Table("embeddings").Where(query).Count(&count).Error)
			require.EqualValues(t, len(rows), count)
			var restored []pgVector
			require.NoError(t, db.Order("source_id").Find(&restored).Error)
			require.Len(t, restored, len(rows))
			for _, row := range restored {
				require.Equal(t, "00123 | rate 12.50%", row.Content)
				require.True(t, row.IsEnabled)
				if name == "valid_vector" {
					require.NotNil(t, row.Embedding)
					require.Len(t, row.Embedding.Slice(), 3)
				} else {
					require.Nil(t, row.Embedding)
				}
			}
		})
	}
}
