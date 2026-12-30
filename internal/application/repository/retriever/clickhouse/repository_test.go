package clickhouse

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"strings"
	"testing"

	chdriver "github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func testIndexInfo() *types.IndexInfo {
	return &types.IndexInfo{
		Content: "hello world", SourceID: "chunk-1", SourceType: types.SourceType(1),
		ChunkID: "chunk-1", KnowledgeID: "kb-1", KnowledgeBaseID: "base-1",
		TagID: "tag-1", IsEnabled: true,
	}
}

func testParams(vec []float32) map[string]any {
	return map[string]any{fieldEmbedding: map[string][]float32{"chunk-1": vec}}
}

const insertSQL3 = "INSERT INTO `weknora_embeddings_3` (source_id, source_type, chunk_id, " +
	"knowledge_id, knowledge_base_id, tag_id, is_enabled, content, embedding)"

// ---------------------------------------------------------------------------
// 构造 / 元信息
// ---------------------------------------------------------------------------

func TestEngineTypeAndSupport(t *testing.T) {
	repo := &clickhouseRepository{}
	assert.Equal(t, types.ClickhouseRetrieverEngineType, repo.EngineType())
	assert.Equal(t, []types.RetrieverType{types.VectorRetrieverType}, repo.Support())
}

func TestBuildOptions(t *testing.T) {
	opt, err := BuildOptions("ch:9000", "default", "secret", "weknora", nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"ch:9000"}, opt.Addr)
	assert.Equal(t, "weknora", opt.Auth.Database)
	assert.Equal(t, "secret", opt.Auth.Password)
	assert.Equal(t, 20, opt.MaxOpenConns)
	assert.Nil(t, opt.DialContext)

	_, err = BuildOptions("", "", "", "", nil)
	require.Error(t, err)

	opt, err = BuildOptions("ch:9000", "", "", "",
		func(context.Context, string) (net.Conn, error) { return nil, errors.New("x") })
	require.NoError(t, err)
	require.NotNil(t, opt.DialContext)
}

func TestNilConnFailsCleanly(t *testing.T) {
	repo := &clickhouseRepository{database: "d", tableBaseName: "t"}
	require.ErrorIs(t, repo.BatchSave(context.Background(),
		[]*types.IndexInfo{testIndexInfo()}, testParams([]float32{1})), errNoConnection)
	_, err := repo.VectorRetrieve(context.Background(), types.RetrieveParams{
		Embedding: []float32{1}, TopK: 1,
	})
	require.ErrorIs(t, err, errNoConnection)
}

// ---------------------------------------------------------------------------
// DDL golden
// ---------------------------------------------------------------------------

func TestBuildCreateTableDDL(t *testing.T) {
	ddl := buildCreateTableDDL("weknora_embeddings_128", 128)
	assert.Contains(t, ddl, "CREATE TABLE IF NOT EXISTS `weknora_embeddings_128`")
	assert.Contains(t, ddl, "ENGINE = ReplacingMergeTree(_version)")
	assert.Contains(t, ddl, "ORDER BY (source_id, source_type)")
	assert.Contains(t, ddl, "_version          UInt64 DEFAULT toUnixTimestamp64Micro(now64(6))")
	assert.Contains(t, ddl, "INDEX idx_emb embedding TYPE vector_similarity('hnsw', 'cosineDistance', 128)")
	assert.NotContains(t, ddl, "PARTITION BY")
}

// ---------------------------------------------------------------------------
// BatchSave
// ---------------------------------------------------------------------------

func TestBatchSave_Guards(t *testing.T) {
	repo, rec := newTestRepo(t)
	ctx := context.Background()

	require.NoError(t, repo.BatchSave(ctx, nil, nil))

	noID := testIndexInfo()
	noID.SourceID = ""
	require.Error(t, repo.BatchSave(ctx, []*types.IndexInfo{noID}, testParams([]float32{1, 2, 3})))

	require.Error(t, repo.BatchSave(ctx, []*types.IndexInfo{testIndexInfo()},
		testParams([]float32{1, float32(math.NaN()), 3})))

	// 空向量跳过：不产生任何写。
	require.NoError(t, repo.BatchSave(ctx, []*types.IndexInfo{testIndexInfo()},
		map[string]any{fieldEmbedding: map[string][]float32{"chunk-1": {}}}))

	_, _, batches := rec.snapshot()
	assert.Empty(t, batches)
}

func TestBatchSave_BatchShape(t *testing.T) {
	repo, rec := newTestRepo(t)

	require.NoError(t, repo.BatchSave(context.Background(),
		[]*types.IndexInfo{testIndexInfo()}, testParams([]float32{0.1, 0.2, 0.3})))

	_, _, batches := rec.snapshot()
	require.Len(t, batches, 1)
	assert.Equal(t, insertSQL3, batches[0].query)
	assert.True(t, batches[0].sent, "Send must be called")
	require.Len(t, batches[0].rows, 1)
	want := []any{
		"chunk-1", 1, "chunk-1", "kb-1", "base-1", "tag-1",
		uint8(1), "hello world",
		[]float32{0.1, 0.2, 0.3},
	}
	assert.Equal(t, want, batches[0].rows[0])
}

func TestBatchSave_DimGrouping(t *testing.T) {
	repo, rec := newTestRepo(t)
	rec.queryHandler = defaultHandler(true, nil)
	infos := []*types.IndexInfo{
		{SourceID: "a", ChunkID: "a", KnowledgeID: "k", KnowledgeBaseID: "kb", IsEnabled: true},
		{SourceID: "b", ChunkID: "b", KnowledgeID: "k", KnowledgeBaseID: "kb", IsEnabled: true},
	}
	params := map[string]any{fieldEmbedding: map[string][]float32{
		"a": {1, 2, 3},
		"b": {1, 2, 3, 4},
	}}
	require.NoError(t, repo.BatchSave(context.Background(), infos, params))

	_, _, batches := rec.snapshot()
	require.Len(t, batches, 2)
	seen := map[string]bool{}
	for _, b := range batches {
		switch {
		case strings.Contains(b.query, "`weknora_embeddings_3`"):
			seen["3"] = true
		case strings.Contains(b.query, "`weknora_embeddings_4`"):
			seen["4"] = true
		}
	}
	assert.Equal(t, map[string]bool{"3": true, "4": true}, seen)
}

func TestBatchSave_EnsureTableFailurePropagates(t *testing.T) {
	repo, rec := newTestRepo(t)
	rec.queryHandler = func(string, []any) (chdriver.Rows, error) {
		return nil, errors.New("dial refused")
	}
	// dim 7 未预置建表缓存，必然走 ensureTable → tableExists 失败路径。
	err := repo.BatchSave(context.Background(), []*types.IndexInfo{testIndexInfo()},
		testParams([]float32{1, 2, 3, 4, 5, 6, 7}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "check table existence")
}

// ---------------------------------------------------------------------------
// VectorRetrieve
// ---------------------------------------------------------------------------

func TestVectorRetrieve_SQLShape(t *testing.T) {
	repo, rec := newTestRepo(t)
	rec.queryHandler = func(q string, args []any) (chdriver.Rows, error) {
		if strings.Contains(q, "cosineDistance") {
			return retrieveRowsKV(), nil
		}
		return defaultHandler(true, nil)(q, args)
	}

	params := types.RetrieveParams{
		Embedding:        []float32{1, 2, 3},
		TopK:             10,
		Threshold:        0.5,
		KnowledgeBaseIDs: []string{"base-1", "base-2"},
		TagIDs:           []string{"t1"},
		ExcludeChunkIDs:  []string{"bad"},
		RetrieverType:    types.VectorRetrieverType,
	}
	results, err := repo.VectorRetrieve(context.Background(), params)
	require.NoError(t, err)

	_, queries, _ := rec.snapshot()
	var retrieve string
	for _, q := range queries {
		if strings.Contains(q.query, "cosineDistance") {
			retrieve = q.query
		}
	}
	require.NotEmpty(t, retrieve)
	assert.Contains(t, retrieve, "FROM `weknora_embeddings_3` FINAL")
	assert.Contains(t, retrieve, "SETTINGS vector_search_filter_strategy = 'prefilter'")
	assert.Contains(t, retrieve, "HAVING score >= ?")
	assert.Contains(t, retrieve, "ORDER BY cosineDistance(embedding, ?) ASC")
	assert.Contains(t, retrieve, "LIMIT ?")
	assert.Contains(t, retrieve, "is_enabled = ?")
	assert.Contains(t, retrieve, "knowledge_base_id IN (?, ?)")
	assert.Contains(t, retrieve, "tag_id IN (?)")
	assert.Contains(t, retrieve, "chunk_id NOT IN (?)")
	// 向量必须走绑定而非字面量拼接
	assert.NotContains(t, retrieve, "[1,2,3]")

	require.Len(t, results, 1)
	require.Len(t, results[0].Results, 1)
	assert.Equal(t, "chunk-1", results[0].Results[0].ID)
	assert.InDelta(t, 0.9, results[0].Results[0].Score, 1e-9)
}

func TestVectorRetrieve_GuardsAndMissingTable(t *testing.T) {
	repo, rec := newTestRepo(t)

	_, err := repo.VectorRetrieve(context.Background(), types.RetrieveParams{TopK: 5})
	require.Error(t, err)
	_, err = repo.VectorRetrieve(context.Background(), types.RetrieveParams{
		Embedding: []float32{float32(math.NaN())}, TopK: 5,
	})
	require.Error(t, err)

	rec.queryHandler = defaultHandler(false, nil)
	results, err := repo.VectorRetrieve(context.Background(), types.RetrieveParams{
		Embedding: []float32{1, 2, 3}, TopK: 5, RetrieverType: types.VectorRetrieverType,
	})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Empty(t, results[0].Results)
}

func TestRetrieve_KeywordsUnsupported(t *testing.T) {
	repo, _ := newTestRepo(t)
	_, err := repo.Retrieve(context.Background(), types.RetrieveParams{
		RetrieverType: types.KeywordsRetrieverType,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not support retriever type")
}

// ---------------------------------------------------------------------------
// Delete / BatchUpdate：同步 mutation 断言
// ---------------------------------------------------------------------------

func TestDeleteByChunkIDList_SyncMutation(t *testing.T) {
	repo, rec := newTestRepo(t)
	rec.queryHandler = defaultHandler(true, nil)

	require.NoError(t, repo.DeleteByChunkIDList(context.Background(), []string{"c1", "c2"}, 3, ""))

	execs, _, _ := rec.snapshot()
	require.Len(t, execs, 1)
	assert.Equal(t,
		"ALTER TABLE `weknora_embeddings_3` DELETE WHERE chunk_id IN (?, ?)"+
			" SETTINGS mutations_sync = 1", execs[0].query)
	assert.Equal(t, []any{"c1", "c2"}, execs[0].args)
}

func TestDelete_MissingTableNoop(t *testing.T) {
	repo, rec := newTestRepo(t)
	rec.queryHandler = defaultHandler(false, nil)
	require.NoError(t, repo.DeleteByKnowledgeIDList(context.Background(), []string{"k1"}, 3, ""))
	execs, _, _ := rec.snapshot()
	assert.Empty(t, execs)
}

func TestBatchUpdateChunkEnabledStatus_AllTables(t *testing.T) {
	repo, rec := newTestRepo(t)
	rec.queryHandler = defaultHandler(true,
		[]string{"weknora_embeddings_3", "weknora_embeddings_128"})

	require.NoError(t, repo.BatchUpdateChunkEnabledStatus(context.Background(),
		map[string]bool{"c1": false}))

	execs, _, _ := rec.snapshot()
	require.Len(t, execs, 2)
	for _, e := range execs {
		assert.Contains(t, e.query, "UPDATE is_enabled = ? WHERE chunk_id IN (?)")
		assert.Contains(t, e.query, "SETTINGS mutations_sync = 1")
		assert.Equal(t, uint8(0), e.args[0])
		assert.Equal(t, "c1", e.args[1])
	}
}

func TestAlterUpdate_RejectsUnknownColumn(t *testing.T) {
	repo, _ := newTestRepo(t)
	require.Error(t, repo.alterUpdate(context.Background(), "t", "content", "x", []string{"c1"}))
}

// ---------------------------------------------------------------------------
// CopyIndices：keyset 分页 + 确定性键（幂等回归）
// ---------------------------------------------------------------------------

func copyRowsFake(ids []string) *fakeRows {
	vals := make([][]any, 0, len(ids))
	for _, id := range ids {
		vals = append(vals, []any{
			id, int32(1), id, "k1", "src-kb", "", uint8(1), "body",
			[]float32{1, 2, 3},
		})
	}
	return &fakeRows{
		cols: []string{
			"source_id", "source_type", "chunk_id", "knowledge_id",
			"knowledge_base_id", "tag_id", "is_enabled", "content", "embedding",
		},
		vals: vals,
	}
}

func TestCopyIndices_KeysetPagingAndDeterministicKeys(t *testing.T) {
	repo, rec := newTestRepo(t)

	page1 := make([]string, copyPageSize)
	for i := range page1 {
		page1[i] = fmt.Sprintf("s%05d", i)
	}
	last := page1[copyPageSize-1]

	var scanCalls int
	rec.queryHandler = func(q string, args []any) (chdriver.Rows, error) {
		if strings.Contains(q, "system.tables") {
			return defaultHandler(true, nil)(q, args)
		}
		scanCalls++
		if scanCalls == 1 {
			require.Contains(t, q, "WHERE knowledge_base_id = ? ORDER BY source_id, source_type LIMIT ?")
			return copyRowsFake(page1), nil
		}
		require.Contains(t, q, "AND source_id > ?")
		require.Equal(t, last, args[1], "keyset cursor must be previous page's last source_id")
		return copyRowsFake([]string{"s99999"}), nil
	}

	require.NoError(t, repo.CopyIndices(context.Background(), "src-kb",
		map[string]string{"k1": "tk1"},
		map[string]string{"s00000": "t-s00000", "s99999": "t-s99999"},
		"dst-kb", 3, ""))

	_, _, batches := rec.snapshot()
	require.Len(t, batches, 2, "one insert batch per page (mapped rows only)")
	require.Len(t, batches[0].rows, 1)
	assert.Equal(t, "t-s00000", batches[0].rows[0][0], "deterministic translated key")
	assert.Equal(t, "t-s00000", batches[0].rows[0][2])
	assert.Equal(t, "dst-kb", batches[0].rows[0][4])
	assert.Equal(t, "t-s99999", batches[1].rows[0][0])
	assert.True(t, batches[0].sent && batches[1].sent)
}

func TestCopyIndices_EmptyMapNoop(t *testing.T) {
	repo, rec := newTestRepo(t)
	require.NoError(t, repo.CopyIndices(context.Background(), "src", nil, nil, "dst", 3, ""))
	execs, queries, batches := rec.snapshot()
	assert.Empty(t, execs)
	assert.Empty(t, queries)
	assert.Empty(t, batches)
}

// ---------------------------------------------------------------------------
// 纯函数
// ---------------------------------------------------------------------------

func TestTranslateSourceID(t *testing.T) {
	assert.Equal(t, "target", translateSourceID("source", "source", "target"))
	assert.Equal(t, "target-q1", translateSourceID("source-q1", "source", "target"))
	assert.Equal(t, "unrelated", translateSourceID("unrelated", "source", "target"))
}

func TestValidateEmbedding(t *testing.T) {
	require.NoError(t, validateEmbedding([]float32{0.1, -2}))
	require.Error(t, validateEmbedding([]float32{float32(math.Inf(-1))}))
}

func TestEstimateStorageSize(t *testing.T) {
	emb := &VectorEmbedding{
		SourceID: "s", ChunkID: "c", KnowledgeID: "k",
		KnowledgeBaseID: "kb", Content: "body", Embedding: []float32{1, 2, 3, 4},
	}
	assert.Greater(t, calculateStorageSize(emb), int64(16))
	// 空行也有固定开销：source_type(8) + 元数据(24)，与 doris 公式一致。
	assert.Equal(t, int64(32), calculateStorageSize(&VectorEmbedding{}))
}

func TestQuoteIdent(t *testing.T) {
	assert.Equal(t, "`a``b`", quoteIdent("a`b"))
}

func TestWhereBuilder(t *testing.T) {
	w := &whereBuilder{}
	clause, args := w.build()
	assert.Equal(t, "1 = 1", clause)
	assert.Empty(t, args)

	w.addIn(fieldTagID, nil)
	clause, _ = w.build()
	assert.Equal(t, "1 = 1", clause)

	w.addEqual(fieldIsEnabled, 1)
	w.addNotIn(fieldChunkID, []string{"a", "b"})
	clause, args = w.build()
	assert.Equal(t, "is_enabled = ? AND chunk_id NOT IN (?, ?)", clause)
	assert.Equal(t, []any{1, "a", "b"}, args)
}
