package clickhouse

// 真实 ClickHouse 集成测试（TEST_PLAN T-INT 组）。
// 门控：环境变量 CLICKHOUSE_TEST_ADDR（native host:port）未设置时整体 skip，
// 与 postgres 集成测试的 DSN-skip 模式一致，保证默认 CI 不依赖外部服务。
//
// 本地运行（S2 实验容器）：
//
//	CLICKHOUSE_TEST_ADDR=localhost:19000 CLICKHOUSE_TEST_USER=exp \
//	CLICKHOUSE_TEST_PASSWORD=exp_pass CLICKHOUSE_TEST_DB=weknora_exp \
//	go test -count=1 -tags '' -run TestIntegration ./internal/application/repository/retriever/clickhouse/

import (
	"context"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

const itDim = 64

func itVector(seed int) []float32 {
	out := make([]float32, itDim)
	acc := uint64(seed)*2654435761 + 1013904223
	for i := range out {
		acc ^= acc << 13
		acc ^= acc >> 7
		acc ^= acc << 17
		out[i] = float32(int64(acc)%2000000)/1000000.0 - 1.0
	}
	return out
}

func newIntegrationRepo(t *testing.T) (*clickhouseRepository, func()) {
	t.Helper()
	addr := os.Getenv("CLICKHOUSE_TEST_ADDR")
	if addr == "" {
		t.Skip("CLICKHOUSE_TEST_ADDR not set; skipping live ClickHouse integration tests")
	}
	opt, err := BuildOptions(addr,
		os.Getenv("CLICKHOUSE_TEST_USER"),
		os.Getenv("CLICKHOUSE_TEST_PASSWORD"),
		os.Getenv("CLICKHOUSE_TEST_DB"), nil)
	require.NoError(t, err)
	conn, err := Open(opt)
	require.NoError(t, err, "integration: clickhouse not reachable")

	database := os.Getenv("CLICKHOUSE_TEST_DB")
	repo := NewClickhouseRetrieveEngineRepository(conn, database,
		&types.IndexConfig{CollectionPrefix: "it_embeddings"}).(*clickhouseRepository)

	cleanup := func() {
		c, cn := context.WithTimeout(context.Background(), 30*time.Second)
		defer cn()
		for _, tbl := range []string{"it_embeddings_" + fmt.Sprint(itDim), "it_embeddings_32"} {
			_ = conn.Exec(c, "DROP TABLE IF EXISTS `"+tbl+"`")
		}
		_ = conn.Close()
	}
	repo.initializedTables.Range(func(k, _ any) bool { repo.initializedTables.Delete(k); return true })
	return repo, cleanup
}

func itInfo(id, kb string) *types.IndexInfo {
	return &types.IndexInfo{
		Content: "body " + id, SourceID: id, SourceType: types.SourceType(1),
		ChunkID: id, KnowledgeID: "k-" + kb, KnowledgeBaseID: kb, IsEnabled: true,
	}
}

func itParams(pairs map[string][]float32) map[string]any {
	return map[string]any{fieldEmbedding: pairs}
}

func countRows(t *testing.T, repo *clickhouseRepository, table, where string, args ...any) int {
	t.Helper()
	ctx := context.Background()
	q := "SELECT count() FROM " + table
	if where != "" {
		q += " WHERE " + where
	}
	var n uint64
	require.NoError(t, repo.conn.QueryRow(ctx, q, args...).Scan(&n))
	return int(n)
}

// T-INT-1：写入 + FINAL 检索，自匹配必须排第一且 score≈1。
func TestIntegration_SaveAndRetrieve(t *testing.T) {
	repo, cleanup := newIntegrationRepo(t)
	defer cleanup()
	ctx := context.Background()

	infos := make([]*types.IndexInfo, 200)
	vecs := make(map[string][]float32)
	for i := range infos {
		id := fmt.Sprintf("c%03d", i)
		infos[i] = itInfo(id, "kbA")
		vecs[id] = itVector(i)
	}
	require.NoError(t, repo.BatchSave(ctx, infos, itParams(vecs)))

	results, err := repo.VectorRetrieve(ctx, types.RetrieveParams{
		Embedding: vecs["c042"], TopK: 5, RetrieverType: types.VectorRetrieverType,
	})
	require.NoError(t, err)
	require.Len(t, results[0].Results, 5)
	assert.Equal(t, "c042", results[0].Results[0].SourceID)
	assert.InDelta(t, 1.0, results[0].Results[0].Score, 1e-5)
}

// T-INT-2：过滤完整度矩阵（S1 E4 缺陷的回归锁）。
func TestIntegration_FilteredCompleteness(t *testing.T) {
	repo, cleanup := newIntegrationRepo(t)
	defer cleanup()
	ctx := context.Background()

	// 1000 行均匀分布到 5 个 KB：kb0(50%)、kb1(20%)、kb2(2%)、kb3(0.5%)、kb4。
	infos := make([]*types.IndexInfo, 1000)
	vecs := make(map[string][]float32)
	kbOf := func(i int) string {
		switch {
		case i < 500:
			return "kb0"
		case i < 700:
			return "kb1"
		case i < 720:
			return "kb2"
		case i < 725:
			return "kb3"
		default:
			return "kb4"
		}
	}
	for i := range infos {
		id := fmt.Sprintf("f%04d", i)
		infos[i] = itInfo(id, kbOf(i))
		vecs[id] = itVector(i * 7)
	}
	require.NoError(t, repo.BatchSave(ctx, infos, itParams(vecs)))

	q := itVector(12345)
	cases := []struct {
		kb   string
		want int
	}{
		{"kb0", 10},
		{"kb1", 10},
		{"kb2", 10},
		{"kb3", 5}, // kb3 只有 5 行：返回 min(TopK, 匹配数)
		{"kb-none", 0},
	}
	for _, tc := range cases {
		results, err := repo.VectorRetrieve(ctx, types.RetrieveParams{
			Embedding: q, TopK: 10, KnowledgeBaseIDs: []string{tc.kb},
			RetrieverType: types.VectorRetrieverType,
		})
		require.NoError(t, err)
		got := len(results[0].Results)
		require.Equal(t, tc.want, got, "completeness for kb=%s", tc.kb)
		for _, r := range results[0].Results {
			assert.Equal(t, tc.kb, r.KnowledgeBaseID, "tenant/KB isolation leak")
		}
	}

	// recall@10 记录：与"真精确扫描"对照。对照查询必须显式关闭向量索引
	// （query_plan_try_use_vector_search = 0，25.8/26.8 均支持），否则它自己
	// 也会走 ANN + 默认 postfilter 而少返/降质，无法充当 ground truth。
	results, err := repo.VectorRetrieve(ctx, types.RetrieveParams{
		Embedding: q, TopK: 10, KnowledgeBaseIDs: []string{"kb1"},
		RetrieverType: types.VectorRetrieverType,
	})
	require.NoError(t, err)
	var exact []string
	rows, err := repo.conn.Query(ctx,
		"SELECT source_id FROM it_embeddings_64 FINAL "+
			"WHERE is_enabled = 1 AND knowledge_base_id IN (?) "+
			"ORDER BY cosineDistance(embedding, ?) ASC LIMIT 10 "+
			"SETTINGS query_plan_try_use_vector_search = 0", "kb1", q)
	require.NoError(t, err)
	for rows.Next() {
		var id string
		require.NoError(t, rows.Scan(&id))
		exact = append(exact, id)
	}
	require.NoError(t, rows.Close())
	var ann []string
	for _, r := range results[0].Results {
		ann = append(ann, r.SourceID)
	}
	assert.ElementsMatch(t, exact, ann, "prefilter ANN top10 must equal exact scan top10")
}

// T-INT-3：同键重写去重 + 版本语义。
func TestIntegration_UpsertDedup(t *testing.T) {
	repo, cleanup := newIntegrationRepo(t)
	defer cleanup()
	ctx := context.Background()

	info := itInfo("dup1", "kbA")
	require.NoError(t, repo.BatchSave(ctx, []*types.IndexInfo{info},
		itParams(map[string][]float32{"dup1": itVector(1)})))
	time.Sleep(10 * time.Millisecond) // 保证 _version（微秒）严格递增
	info2 := itInfo("dup1", "kbA")
	info2.Content = "updated body"
	require.NoError(t, repo.BatchSave(ctx, []*types.IndexInfo{info2},
		itParams(map[string][]float32{"dup1": itVector(2)})))

	require.Equal(t, 2, countRows(t, repo, "it_embeddings_64", "source_id = 'dup1'"),
		"raw rows before merge still contain both versions")
	require.Equal(t, 1, countRows(t, repo, "it_embeddings_64 FINAL", "source_id = 'dup1'"))

	var content string
	require.NoError(t, repo.conn.QueryRow(ctx,
		"SELECT content FROM it_embeddings_64 FINAL WHERE source_id = 'dup1'").Scan(&content))
	assert.Equal(t, "updated body", content, "latest version must win")
}

// T-INT-4：删除与禁用的同步可见性（S1 E6a 缺陷的回归锁）。
func TestIntegration_DeleteAndDisableVisibility(t *testing.T) {
	repo, cleanup := newIntegrationRepo(t)
	defer cleanup()
	ctx := context.Background()

	infos := make([]*types.IndexInfo, 50)
	vecs := map[string][]float32{}
	for i := range infos {
		id := fmt.Sprintf("d%02d", i)
		infos[i] = itInfo(id, "kbA")
		vecs[id] = itVector(1000 + i)
	}
	require.NoError(t, repo.BatchSave(ctx, infos, itParams(vecs)))

	require.NoError(t, repo.DeleteByChunkIDList(ctx, []string{"d00", "d01"}, itDim, ""))
	require.Equal(t, 0, countRows(t, repo, "it_embeddings_64", "chunk_id IN ('d00','d01')"),
		"sync mutation must remove rows before return")

	// 禁用后立即从检索中消失
	require.NoError(t, repo.BatchUpdateChunkEnabledStatus(ctx, map[string]bool{"d02": false}))
	results, err := repo.VectorRetrieve(ctx, types.RetrieveParams{
		Embedding: vecs["d02"], TopK: 50, RetrieverType: types.VectorRetrieverType,
	})
	require.NoError(t, err)
	for _, r := range results[0].Results {
		assert.NotEqual(t, "d02", r.ChunkID, "disabled chunk must not be retrievable")
	}

	// 标签更新可见
	require.NoError(t, repo.BatchUpdateChunkTagID(ctx, map[string]string{"d03": "tagX"}))
	results, err = repo.VectorRetrieve(ctx, types.RetrieveParams{
		Embedding: vecs["d03"], TopK: 50, TagIDs: []string{"tagX"},
		RetrieverType: types.VectorRetrieverType,
	})
	require.NoError(t, err)
	require.Len(t, results[0].Results, 1)
	assert.Equal(t, "d03", results[0].Results[0].ChunkID)
}

// T-INT-5：CopyIndices 端到端 + 重放幂等。
func TestIntegration_CopyIndicesIdempotent(t *testing.T) {
	repo, cleanup := newIntegrationRepo(t)
	defer cleanup()
	ctx := context.Background()

	infos := make([]*types.IndexInfo, 30)
	vecs := map[string][]float32{}
	for i := range infos {
		id := fmt.Sprintf("s%02d", i)
		infos[i] = itInfo(id, "srcKB")
		vecs[id] = itVector(2000 + i)
		// 生成型问题行：source = chunk-qN
	}
	require.NoError(t, repo.BatchSave(ctx, infos, itParams(vecs)))

	chunkMap := map[string]string{}
	for i := range infos {
		id := fmt.Sprintf("s%02d", i)
		chunkMap[id] = "t-" + id
	}
	kbMap := map[string]string{"k-srcKB": "k-dstKB"}

	require.NoError(t, repo.CopyIndices(ctx, "srcKB", kbMap, chunkMap, "dstKB", itDim, ""))
	require.Equal(t, 30, countRows(t, repo, "it_embeddings_64 FINAL", "knowledge_base_id = 'dstKB'"))

	// 重放：目标行数不变（确定性键 + RMT 去重）
	require.NoError(t, repo.CopyIndices(ctx, "srcKB", kbMap, chunkMap, "dstKB", itDim, ""))
	require.Equal(t, 30, countRows(t, repo, "it_embeddings_64 FINAL", "knowledge_base_id = 'dstKB'"),
		"CopyIndices replay must be idempotent")

	// 源不受影响
	require.Equal(t, 30, countRows(t, repo, "it_embeddings_64 FINAL", "knowledge_base_id = 'srcKB'"))

	// 目标可检索且源查询不串库
	results, err := repo.VectorRetrieve(ctx, types.RetrieveParams{
		Embedding: vecs["s00"], TopK: 10, KnowledgeBaseIDs: []string{"dstKB"},
		RetrieverType: types.VectorRetrieverType,
	})
	require.NoError(t, err)
	require.NotEmpty(t, results[0].Results)
	assert.Equal(t, "dstKB", results[0].Results[0].KnowledgeBaseID)
}

// T-INT-6：多维度表共存。
func TestIntegration_MultiDimension(t *testing.T) {
	repo, cleanup := newIntegrationRepo(t)
	defer cleanup()
	ctx := context.Background()

	repo.initializedTables.Range(func(k, _ any) bool { repo.initializedTables.Delete(k); return true })

	small := itInfo("m64", "kbA")
	tiny := itInfo("m32", "kbA")
	require.NoError(t, repo.BatchSave(ctx, []*types.IndexInfo{small},
		itParams(map[string][]float32{"m64": itVector(1)})))
	v32 := make([]float32, 32)
	copy(v32, itVector(2))
	require.NoError(t, repo.BatchSave(ctx, []*types.IndexInfo{tiny},
		itParams(map[string][]float32{"m32": v32})))

	r64, err := repo.VectorRetrieve(ctx, types.RetrieveParams{
		Embedding: itVector(1), TopK: 1, RetrieverType: types.VectorRetrieverType,
	})
	require.NoError(t, err)
	require.Len(t, r64[0].Results, 1)
	assert.Equal(t, "m64", r64[0].Results[0].SourceID)

	r32, err := repo.VectorRetrieve(ctx, types.RetrieveParams{
		Embedding: v32, TopK: 1, RetrieverType: types.VectorRetrieverType,
	})
	require.NoError(t, err)
	require.Len(t, r32[0].Results, 1)
	assert.Equal(t, "m32", r32[0].Results[0].SourceID)
}

// 并发：写入与检索交叠不得产生错误；行数正确。
func TestIntegration_ConcurrentSaveRetrieve(t *testing.T) {
	repo, cleanup := newIntegrationRepo(t)
	defer cleanup()
	ctx := context.Background()

	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			infos := make([]*types.IndexInfo, 25)
			vecs := map[string][]float32{}
			for i := range infos {
				id := fmt.Sprintf("w%d-%02d", w, i)
				infos[i] = itInfo(id, "kbA")
				vecs[id] = itVector(w*100 + i)
			}
			if err := repo.BatchSave(ctx, infos, itParams(vecs)); err != nil {
				errCh <- err
			}
		}(w)
	}
	for q := 0; q < 4; q++ {
		wg.Add(1)
		go func(q int) {
			defer wg.Done()
			_, err := repo.VectorRetrieve(ctx, types.RetrieveParams{
				Embedding: itVector(q), TopK: 10, RetrieverType: types.VectorRetrieverType,
			})
			if err != nil && !strings.Contains(err.Error(), "does not exist") {
				errCh <- err
			}
		}(q)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent op failed: %v", err)
	}
	require.Equal(t, 200, countRows(t, repo, "it_embeddings_64 FINAL", ""))
}

// T-INT-8（S2.5 T4）：删除返回后延迟重写同键——mutation 只作用于已存在
// parts，后写行不得被误删；FINAL 立即读到新内容（实验 E6c 的回归锁）。
func TestIntegration_DeleteThenDelayedRewrite(t *testing.T) {
	repo, cleanup := newIntegrationRepo(t)
	defer cleanup()
	ctx := context.Background()

	info := itInfo("late1", "kbA")
	require.NoError(t, repo.BatchSave(ctx, []*types.IndexInfo{info},
		itParams(map[string][]float32{"late1": itVector(1)})))
	require.NoError(t, repo.DeleteByChunkIDList(ctx, []string{"late1"}, itDim, ""))
	require.Equal(t, 0, countRows(t, repo, "it_embeddings_64", "source_id = 'late1'"))

	// 删除成功返回之后再写入同键（模拟上层"删除→重处理"流水线的延迟写）。
	time.Sleep(50 * time.Millisecond)
	info2 := itInfo("late1", "kbA")
	info2.Content = "rewritten body"
	require.NoError(t, repo.BatchSave(ctx, []*types.IndexInfo{info2},
		itParams(map[string][]float32{"late1": itVector(2)})))

	require.Equal(t, 1, countRows(t, repo, "it_embeddings_64 FINAL", "source_id = 'late1'"),
		"row written after delete must survive the earlier mutation")
	results, err := repo.VectorRetrieve(ctx, types.RetrieveParams{
		Embedding: itVector(2), TopK: 1, RetrieverType: types.VectorRetrieverType,
	})
	require.NoError(t, err)
	require.Len(t, results[0].Results, 1)
	assert.Equal(t, "late1", results[0].Results[0].SourceID)
	assert.Equal(t, "rewritten body", results[0].Results[0].Content)
}

// T-INT-9（S2.5 T4）：写入超时/取消 → 无部分行残留；换新 context 重试成功。
func TestIntegration_CancelledWriteRetry(t *testing.T) {
	repo, cleanup := newIntegrationRepo(t)
	defer cleanup()
	ctx := context.Background()

	// 先建表（否则取消的写入连表都未创建，无法断言"零残留"）。
	require.NoError(t, repo.BatchSave(ctx, []*types.IndexInfo{itInfo("sentinel", "kbA")},
		itParams(map[string][]float32{"sentinel": itVector(0)})))

	infos := make([]*types.IndexInfo, 10)
	vecs := map[string][]float32{}
	for i := range infos {
		id := fmt.Sprintf("to%02d", i)
		infos[i] = itInfo(id, "kbA")
		vecs[id] = itVector(3000 + i)
	}

	deadCtx, cancel := context.WithCancel(ctx)
	cancel()
	err := repo.BatchSave(deadCtx, infos, itParams(vecs))
	require.Error(t, err, "cancelled context must fail the write")
	require.Equal(t, 0, countRows(t, repo, "it_embeddings_64", "chunk_id LIKE 'to%'"),
		"failed write must not leave partial rows")

	// 上层重试语义：同一批换新 context 重放，成功且无重复。
	require.NoError(t, repo.BatchSave(ctx, infos, itParams(vecs)))
	require.Equal(t, 10, countRows(t, repo, "it_embeddings_64 FINAL", "chunk_id LIKE 'to%'"))
}

// T-INT-10（S2.5 T4）：跨维度部分失败 + 整批重试补偿。
// 预置一张坏 schema 的 32 维表使该维度组写入失败；64 维组可能先成功
// （map 遍历序不确定）。契约：BatchSave 返回错误后，上层整批重试必须
// 安全（RMT 同键去重），最终每个键恰好一行。
func TestIntegration_PartialFailureCompensation(t *testing.T) {
	repo, cleanup := newIntegrationRepo(t)
	defer cleanup()
	ctx := context.Background()

	// 坏表：缺列，INSERT 全列列表必然失败；ensureTable 的 IF NOT EXISTS 不会修复它。
	require.NoError(t, repo.conn.Exec(ctx,
		"CREATE TABLE it_embeddings_32 (source_id String) ENGINE = MergeTree ORDER BY source_id"))

	v32 := make([]float32, 32)
	copy(v32, itVector(2))
	infos := []*types.IndexInfo{itInfo("pf64", "kbA"), itInfo("pf32", "kbA")}
	vecs := map[string][]float32{"pf64": itVector(1), "pf32": v32}

	err := repo.BatchSave(ctx, infos, itParams(vecs))
	require.Error(t, err, "broken dim-32 table must fail the batch")
	assert.Contains(t, err.Error(), "dim=32")

	// 修复环境后整批重试（上层补偿路径）。
	require.NoError(t, repo.conn.Exec(ctx, "DROP TABLE it_embeddings_32"))
	repo.initializedTables.Delete(32)
	require.NoError(t, repo.BatchSave(ctx, infos, itParams(vecs)))

	require.Equal(t, 1, countRows(t, repo, "it_embeddings_64 FINAL", "source_id = 'pf64'"),
		"retry after partial success must not duplicate the already-written group")
	require.Equal(t, 1, countRows(t, repo, "it_embeddings_32 FINAL", "source_id = 'pf32'"))

	// 校验失败（NaN）发生在任何写入之前：整批拒绝，零残留。
	bad := itVector(3)
	bad[0] = float32(math.NaN())
	err = repo.BatchSave(ctx, []*types.IndexInfo{itInfo("ok1", "kbA"), itInfo("nan1", "kbA")},
		itParams(map[string][]float32{"ok1": itVector(4), "nan1": bad}))
	require.Error(t, err)
	require.Equal(t, 0, countRows(t, repo, "it_embeddings_64", "source_id IN ('ok1','nan1')"),
		"validation failure must reject the whole batch before any insert")
}

// T-INT-11（S2.5 T4）：多租户共享同一 ClickHouse 库——不同 CollectionPrefix
// 的仓储实例互不可见，同 chunk ID 不串数据。
func TestIntegration_TenantPrefixIsolation(t *testing.T) {
	repo, cleanup := newIntegrationRepo(t)
	defer cleanup()
	ctx := context.Background()

	repoB := NewClickhouseRetrieveEngineRepository(repo.conn, repo.database,
		&types.IndexConfig{CollectionPrefix: "it_tenantb"}).(*clickhouseRepository)
	defer func() {
		_ = repo.conn.Exec(context.Background(), "DROP TABLE IF EXISTS it_tenantb_64")
	}()

	infoA := itInfo("shared-id", "kbA")
	infoA.Content = "tenant A secret"
	require.NoError(t, repo.BatchSave(ctx, []*types.IndexInfo{infoA},
		itParams(map[string][]float32{"shared-id": itVector(1)})))

	infoB := itInfo("shared-id", "kbA")
	infoB.Content = "tenant B secret"
	require.NoError(t, repoB.BatchSave(ctx, []*types.IndexInfo{infoB},
		itParams(map[string][]float32{"shared-id": itVector(2)})))

	rA, err := repo.VectorRetrieve(ctx, types.RetrieveParams{
		Embedding: itVector(1), TopK: 10, RetrieverType: types.VectorRetrieverType,
	})
	require.NoError(t, err)
	require.Len(t, rA[0].Results, 1)
	assert.Equal(t, "tenant A secret", rA[0].Results[0].Content)

	rB, err := repoB.VectorRetrieve(ctx, types.RetrieveParams{
		Embedding: itVector(2), TopK: 10, RetrieverType: types.VectorRetrieverType,
	})
	require.NoError(t, err)
	require.Len(t, rB[0].Results, 1)
	assert.Equal(t, "tenant B secret", rB[0].Results[0].Content)

	// 租户 A 删除同 ID 不影响租户 B。
	require.NoError(t, repo.DeleteByChunkIDList(ctx, []string{"shared-id"}, itDim, ""))
	require.Equal(t, 1, countRows(t, repo, "it_tenantb_64 FINAL", "source_id = 'shared-id'"))
}

// T-INT-12（S2.5 T4）：同键并发重复写——FINAL 恰好一行，内容为并发写入
// 版本之一（_version 最大者胜）；并发禁用×写入不产生错误，收敛后同步
// 禁用立即生效（mutation 只覆盖已存在 parts，最终状态由上层重放保证）。
func TestIntegration_ConcurrentSameKeyAndDisable(t *testing.T) {
	repo, cleanup := newIntegrationRepo(t)
	defer cleanup()
	ctx := context.Background()

	// 8 个 goroutine 并发写同一业务键，不同内容/向量。
	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	contents := make([]string, 8)
	for w := 0; w < 8; w++ {
		contents[w] = fmt.Sprintf("racer-%d", w)
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			info := itInfo("race1", "kbA")
			info.Content = contents[w]
			if err := repo.BatchSave(ctx, []*types.IndexInfo{info},
				itParams(map[string][]float32{"race1": itVector(w)})); err != nil {
				errCh <- err
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent same-key save failed: %v", err)
	}
	require.Equal(t, 1, countRows(t, repo, "it_embeddings_64 FINAL", "source_id = 'race1'"))
	var content string
	require.NoError(t, repo.conn.QueryRow(ctx,
		"SELECT content FROM it_embeddings_64 FINAL WHERE source_id = 'race1'").Scan(&content))
	assert.Contains(t, contents, content, "winning row must be one of the written versions")

	// 并发：新行写入 × 对固定 ID 集反复禁用。
	errCh2 := make(chan error, 16)
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			infos := make([]*types.IndexInfo, 10)
			vecs := map[string][]float32{}
			for i := range infos {
				id := fmt.Sprintf("cd%d-%02d", w, i)
				infos[i] = itInfo(id, "kbA")
				vecs[id] = itVector(4000 + w*10 + i)
			}
			if err := repo.BatchSave(ctx, infos, itParams(vecs)); err != nil {
				errCh2 <- err
			}
		}(w)
	}
	for d := 0; d < 2; d++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for round := 0; round < 3; round++ {
				if err := repo.BatchUpdateChunkEnabledStatus(ctx,
					map[string]bool{"cd0-00": false, "cd0-01": false}); err != nil {
					errCh2 <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh2)
	for err := range errCh2 {
		t.Fatalf("concurrent disable/save failed: %v", err)
	}
	require.Equal(t, 40, countRows(t, repo, "it_embeddings_64 FINAL", "chunk_id LIKE 'cd%'"),
		"disable mutations must not delete rows")

	// 收敛后上层重放禁用：同步返回即不可检索。
	require.NoError(t, repo.BatchUpdateChunkEnabledStatus(ctx,
		map[string]bool{"cd0-00": false, "cd0-01": false}))
	results, err := repo.VectorRetrieve(ctx, types.RetrieveParams{
		Embedding: itVector(4000), TopK: 50, KnowledgeBaseIDs: []string{"kbA"},
		RetrieverType: types.VectorRetrieverType,
	})
	require.NoError(t, err)
	for _, r := range results[0].Results {
		assert.NotContains(t, []string{"cd0-00", "cd0-01"}, r.ChunkID)
	}
}

// T-INT-13（S2.5 T4）：按 knowledge_id / source_id 删除的同步可见性
// （T-INT-4 只覆盖了 chunk_id 路径）。
func TestIntegration_DeleteByKnowledgeAndSourceID(t *testing.T) {
	repo, cleanup := newIntegrationRepo(t)
	defer cleanup()
	ctx := context.Background()

	infos := make([]*types.IndexInfo, 30)
	vecs := map[string][]float32{}
	for i := range infos {
		id := fmt.Sprintf("dk%02d", i)
		kb := "kbA"
		if i >= 20 {
			kb = "kbB" // knowledge_id = k-kbB
		}
		infos[i] = itInfo(id, kb)
		vecs[id] = itVector(5000 + i)
	}
	require.NoError(t, repo.BatchSave(ctx, infos, itParams(vecs)))

	require.NoError(t, repo.DeleteByKnowledgeIDList(ctx, []string{"k-kbA"}, itDim, ""))
	require.Equal(t, 0, countRows(t, repo, "it_embeddings_64", "knowledge_id = 'k-kbA'"))
	require.Equal(t, 10, countRows(t, repo, "it_embeddings_64", "knowledge_id = 'k-kbB'"),
		"delete by knowledge_id must not touch other knowledge")

	require.NoError(t, repo.DeleteBySourceIDList(ctx, []string{"dk20", "dk21"}, itDim, ""))
	require.Equal(t, 8, countRows(t, repo, "it_embeddings_64", ""))

	// 空列表 / 不存在的表：no-op 不报错。
	require.NoError(t, repo.DeleteBySourceIDList(ctx, nil, itDim, ""))
	require.NoError(t, repo.DeleteByChunkIDList(ctx, []string{"nope"}, 32, ""))
}

// 连接失败路径：错误可读、不 panic。
func TestIntegration_BadAddressFailsCleanly(t *testing.T) {
	if os.Getenv("CLICKHOUSE_TEST_ADDR") == "" {
		t.Skip("CLICKHOUSE_TEST_ADDR not set")
	}
	opt, err := BuildOptions("127.0.0.1:1", "", "", "nope", nil)
	require.NoError(t, err)
	conn, err := Open(opt)
	if err == nil {
		defer func() { _ = conn.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = conn.Ping(ctx)
	}
	require.Error(t, err)
}
