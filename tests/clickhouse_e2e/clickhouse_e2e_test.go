// Package clickhouse_e2e_test 是 ClickHouse 检索引擎的全链路端到端测试：
// 真实编译的标准版 WeKnora 服务子进程（PostgreSQL 业务库 + ClickHouse 检索
// 引擎 + 本地文件存储 + 无 Redis 同步任务执行器）+ 进程内确定性 Embedding
// mock（OpenAI 兼容 /v1/embeddings，词袋哈希向量，无外部模型凭据）。
//
// 覆盖：注册/登录 → 模型注册 → 建库 → Markdown 上传 → 异步解析/切片/
// Embedding/写入 ClickHouse → knowledge-search 返回正文 → KB 过滤 →
// 多租户隔离 → chunk 禁用/启用 → 标签过滤 → 知识删除 → 重处理 →
// reuse_vectors 移动的干净拒绝（PR1 未实现 KnowledgeIndexMover）→
// reparse 模式移动 → KB 复制（CopyIndices 真实链路）。
//
// 门控：CLICKHOUSE_TEST_ADDR（native host:port）与 E2E_PG_DSN 均未设置时
// 整体 skip，默认 CI 不依赖外部服务。测试自建并清理独立的
// weknora_ch_e2e 数据库（PG 与 CH 两侧），不触碰开发库。
//
// 本地运行（S2.5 实验环境）：
//
//	CLICKHOUSE_TEST_ADDR=localhost:29000 CLICKHOUSE_TEST_USER=exp \
//	CLICKHOUSE_TEST_PASSWORD=exp_pass \
//	E2E_PG_DSN='postgres://postgres:postgres123%21%40%23@localhost:5432/WeKnora?sslmode=disable' \
//	go test -count=1 -timeout 600s -run TestClickHouseEndToEnd ./tests/clickhouse_e2e/
package clickhouse_e2e_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"

	clickhouseRepo "github.com/Tencent/WeKnora/internal/application/repository/retriever/clickhouse"
)

const (
	e2eDims = 64
	e2eDB   = "weknora_ch_e2e"
)

// deterministicEmbedding 词袋哈希向量：同一词集合的文本余弦相似度高，
// 查询与命中 chunk 共享关键词即可稳定召回，无需真实模型。
func deterministicEmbedding(text string) []float32 {
	vec := make([]float32, e2eDims)
	for _, tok := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		h := fnv.New32a()
		_, _ = h.Write([]byte(tok))
		vec[h.Sum32()%e2eDims] += 1
	}
	var norm float64
	for _, v := range vec {
		norm += float64(v) * float64(v)
	}
	if norm > 0 {
		for i := range vec {
			vec[i] = float32(float64(vec[i]) / math.Sqrt(norm))
		}
	} else {
		vec[0] = 1 // 空文本兜底，避免零向量被引擎拒绝
	}
	return vec
}

func startMockModelServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
			Input any    `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var inputs []string
		switch v := req.Input.(type) {
		case string:
			inputs = []string{v}
		case []any:
			for _, item := range v {
				inputs = append(inputs, fmt.Sprint(item))
			}
		default:
			inputs = []string{fmt.Sprint(v)}
		}
		data := make([]map[string]any, len(inputs))
		for i, text := range inputs {
			data[i] = map[string]any{
				"object": "embedding", "index": i,
				"embedding": deterministicEmbedding(text),
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list", "model": req.Model, "data": data,
			"usage": map[string]int{"prompt_tokens": 8, "total_tokens": 8},
		})
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-e2e", "object": "chat.completion", "created": time.Now().Unix(),
			"choices": []map[string]any{{
				"index": 0, "finish_reason": "stop",
				"message": map[string]string{"role": "assistant", "content": "mock summary"},
			}},
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func findRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	require.NoError(t, err)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		require.NotEqual(t, dir, parent, "could not locate repository root")
		dir = parent
	}
}

func allocateFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}

// setupDatabases 在 PG 与 CH 两侧各建一个独立的 e2e 数据库，返回 PG 连接
// 参数；t.Cleanup 负责删除。绝不复用/清空开发库。
func setupDatabases(t *testing.T) (host, port, user, password string) {
	t.Helper()
	dsn := os.Getenv("E2E_PG_DSN")
	u, err := url.Parse(dsn)
	require.NoError(t, err, "E2E_PG_DSN must be a postgres:// URL")
	password, _ = u.User.Password()
	user = u.User.Username()
	host = u.Hostname()
	port = u.Port()
	if port == "" {
		port = "5432"
	}

	maint := *u
	maint.Path = "/postgres"
	db, err := sql.Open("pgx", maint.String())
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err = db.ExecContext(ctx, "DROP DATABASE IF EXISTS "+e2eDB+" WITH (FORCE)")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "CREATE DATABASE "+e2eDB)
	require.NoError(t, err)
	t.Cleanup(func() {
		d2, e2 := sql.Open("pgx", maint.String())
		if e2 != nil {
			return
		}
		defer func() { _ = d2.Close() }()
		c2, cn2 := context.WithTimeout(context.Background(), 30*time.Second)
		defer cn2()
		_, _ = d2.ExecContext(c2, "DROP DATABASE IF EXISTS "+e2eDB+" WITH (FORCE)")
	})

	opt, err := clickhouseRepo.BuildOptions(os.Getenv("CLICKHOUSE_TEST_ADDR"),
		os.Getenv("CLICKHOUSE_TEST_USER"), os.Getenv("CLICKHOUSE_TEST_PASSWORD"), "default", nil)
	require.NoError(t, err)
	conn, err := clickhouseRepo.Open(opt)
	require.NoError(t, err, "clickhouse not reachable")
	defer func() { _ = conn.Close() }()
	cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer ccancel()
	require.NoError(t, conn.Exec(cctx, "CREATE DATABASE IF NOT EXISTS "+e2eDB))
	t.Cleanup(func() {
		c2, err2 := clickhouseRepo.Open(opt)
		if err2 != nil {
			return
		}
		defer func() { _ = c2.Close() }()
		c3, cn3 := context.WithTimeout(context.Background(), 30*time.Second)
		defer cn3()
		_ = c2.Exec(c3, "DROP DATABASE IF EXISTS "+e2eDB+" SYNC")
	})
	return host, port, user, password
}

func TestClickHouseEndToEnd(t *testing.T) {
	if os.Getenv("CLICKHOUSE_TEST_ADDR") == "" || os.Getenv("E2E_PG_DSN") == "" {
		t.Skip("CLICKHOUSE_TEST_ADDR / E2E_PG_DSN not set; skipping ClickHouse end-to-end test")
	}
	pgHost, pgPort, pgUser, pgPass := setupDatabases(t)
	repoRoot := findRepoRoot(t)
	mockSrv := startMockModelServer(t)

	workDir := t.TempDir()
	require.NoError(t, os.Symlink(filepath.Join(repoRoot, "config"), filepath.Join(workDir, "config")))
	require.NoError(t, os.Symlink(filepath.Join(repoRoot, "migrations"), filepath.Join(workDir, "migrations")))

	binPath := filepath.Join(workDir, "WeKnora-e2e")
	buildCmd := exec.Command("go", "build",
		"-ldflags", "-X google.golang.org/protobuf/reflect/protoregistry.conflictPolicy=warn",
		"-o", binPath, "./cmd/server")
	buildCmd.Dir = repoRoot
	buildCmd.Env = append(os.Environ(), "CGO_ENABLED=1")
	buildOut, err := buildCmd.CombinedOutput()
	require.NoErrorf(t, err, "build WeKnora failed:\n%s", string(buildOut))

	port := allocateFreePort(t)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	var serverLogs syncBuffer
	srvCmd := exec.Command(binPath)
	srvCmd.Dir = workDir
	srvCmd.Stdout = &serverLogs
	srvCmd.Stderr = &serverLogs
	srvCmd.Env = append(os.Environ(),
		"ENV_FILE=",
		"REDIS_ADDR=",
		"NO_PROXY=127.0.0.1,localhost",
		"no_proxy=127.0.0.1,localhost",
		"GIN_MODE=debug",
		"LOG_LEVEL=info",
		"SERVER_HOST=127.0.0.1",
		"SERVER_PORT="+strconv.Itoa(port),
		"DB_DRIVER=postgres",
		"DB_HOST="+pgHost,
		"DB_PORT="+pgPort,
		"DB_USER="+pgUser,
		"DB_PASSWORD="+pgPass,
		"DB_NAME="+e2eDB,
		"AUTO_MIGRATE=true",
		"RETRIEVE_DRIVER=clickhouse",
		"CLICKHOUSE_ADDR="+os.Getenv("CLICKHOUSE_TEST_ADDR"),
		"CLICKHOUSE_DATABASE="+e2eDB,
		"CLICKHOUSE_USERNAME="+os.Getenv("CLICKHOUSE_TEST_USER"),
		"CLICKHOUSE_PASSWORD="+os.Getenv("CLICKHOUSE_TEST_PASSWORD"),
		"STORAGE_TYPE=local",
		"LOCAL_STORAGE_BASE_DIR="+filepath.Join(workDir, "data", "files"),
		"STREAM_MANAGER_TYPE=memory",
		"JWT_SECRET=clickhouse-e2e-jwt-secret-at-least-32-bytes!!",
		"SYSTEM_AES_KEY=0123456789abcdef0123456789abcdef",
		"NEO4J_ENABLE=false",
		"WEKNORA_SANDBOX_MODE=disabled",
		"ENABLE_GRAPH_RAG=false",
		"DISABLE_REGISTRATION=false",
		"SSRF_WHITELIST=127.0.0.1,localhost",
		"CONCURRENCY_POOL_SIZE=2",
	)
	require.NoError(t, srvCmd.Start())
	var waitErr error
	done := make(chan struct{})
	go func() {
		waitErr = srvCmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			if srvCmd.Process != nil {
				_ = srvCmd.Process.Signal(syscall.SIGTERM)
			}
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				if srvCmd.Process != nil {
					_ = srvCmd.Process.Kill()
				}
				<-done
			}
		}
		if t.Failed() {
			t.Logf("WeKnora server logs:\n%s", serverLogs.String())
		}
	})

	client := &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{Proxy: nil}}
	waitForHealth(t, client, baseURL, done, func() error { return waitErr }, &serverLogs)

	// 1. 两个租户（多租户隔离用）。
	token1 := registerAndLogin(t, client, baseURL, "ch-e2e-user1", "user1@example.com")
	token2 := registerAndLogin(t, client, baseURL, "ch-e2e-user2", "user2@example.com")

	// 2. 各租户注册确定性 Embedding 模型与 mock 摘要模型。
	embed1 := createEmbedModel(t, client, baseURL, token1, mockSrv.URL, "e2e-embed-1")
	chat1 := createChatModel(t, client, baseURL, token1, mockSrv.URL, "e2e-chat-1")
	embed2 := createEmbedModel(t, client, baseURL, token2, mockSrv.URL, "e2e-embed-2")
	chat2 := createChatModel(t, client, baseURL, token2, mockSrv.URL, "e2e-chat-2")

	// 3. 建库：租户1 两个 KB（KB 过滤用），租户2 一个 KB（隔离用）。
	kbA := createKB(t, client, baseURL, token1, "CH E2E KB A", embed1, chat1)
	kbA2 := createKB(t, client, baseURL, token1, "CH E2E KB A2", embed1, chat1)
	kbB := createKB(t, client, baseURL, token2, "CH E2E KB B", embed2, chat2)

	// 4. 上传 → 解析 → 切片 → Embedding → ClickHouse。
	const zephyrDoc = "# Zephyr Deployment\n\nCodename Zephyr-9317 handles the clickhouse retrieval rollout."
	const quokkaDoc = "# Quokka Notes\n\nQuokka-5521 describes the postgres baseline comparison."
	const appendixDoc = "# Appendix\n\nZephyr-9317 appendix lives in the second knowledge base."
	docZ := uploadMarkdown(t, client, baseURL, token1, kbA, "zephyr.md", zephyrDoc)
	docQ := uploadMarkdown(t, client, baseURL, token1, kbA, "quokka.md", quokkaDoc)
	docApp := uploadMarkdown(t, client, baseURL, token1, kbA2, "appendix.md", appendixDoc)
	docZ2 := uploadMarkdown(t, client, baseURL, token2, kbB, "zephyr-tenant2.md", zephyrDoc)
	for _, d := range []struct{ token, id string }{
		{token1, docZ}, {token1, docQ}, {token1, docApp}, {token2, docZ2},
	} {
		waitKnowledgeIndexed(t, client, baseURL, d.token, d.id, 90*time.Second)
	}

	search := func(token, query string, kbIDs []string, extra map[string]any) []searchHit {
		t.Helper()
		body := map[string]any{
			"query":                  query,
			"knowledge_base_ids":     kbIDs,
			"match_count":            10,
			"vector_threshold":       0.01,
			"disable_keywords_match": true,
			"rerank":                 map[string]any{"enabled": false},
		}
		for k, v := range extra {
			body[k] = v
		}
		var resp struct {
			Success bool        `json:"success"`
			Data    []searchHit `json:"data"`
		}
		doJSON(t, client, http.MethodPost, baseURL+"/api/v1/knowledge-search", token, body, http.StatusOK, &resp)
		require.True(t, resp.Success)
		return resp.Data
	}

	// 5. 检索返回正文：Zephyr 查询命中 docZ，且排序在 Quokka 之前。
	hits := search(token1, "Zephyr-9317", []string{kbA}, nil)
	require.NotEmpty(t, hits, "vector search must return the indexed chunk")
	require.Contains(t, hits[0].Content, "Zephyr-9317")
	require.Equal(t, docZ, hits[0].KnowledgeID)
	for _, h := range hits {
		require.Contains(t, []string{docZ, docQ}, h.KnowledgeID, "KB filter leak")
	}

	// 6. KB 过滤：kbA2 只返回附录。
	hits = search(token1, "Zephyr-9317", []string{kbA2}, nil)
	require.NotEmpty(t, hits)
	for _, h := range hits {
		require.Equal(t, docApp, h.KnowledgeID)
	}

	// 7. 多租户隔离：租户2 能搜到自己的副本；跨租户访问被拒或空结果。
	hits = search(token2, "Zephyr-9317", []string{kbB}, nil)
	require.NotEmpty(t, hits)
	require.Equal(t, docZ2, hits[0].KnowledgeID)
	for _, cross := range []struct{ token, kb string }{{token1, kbB}, {token2, kbA}} {
		status, raw := doJSONRaw(t, client, http.MethodPost, baseURL+"/api/v1/knowledge-search", cross.token,
			map[string]any{
				"query": "Zephyr-9317", "knowledge_base_ids": []string{cross.kb},
				"match_count": 10, "vector_threshold": 0.01,
				"disable_keywords_match": true, "rerank": map[string]any{"enabled": false},
			})
		if status == http.StatusOK {
			var resp struct {
				Data []searchHit `json:"data"`
			}
			require.NoError(t, json.Unmarshal(raw, &resp))
			require.Empty(t, resp.Data, "cross-tenant search must not leak chunks")
		} else {
			require.Contains(t, []int{http.StatusForbidden, http.StatusNotFound, http.StatusBadRequest}, status)
		}
	}

	// 8. chunk 禁用 → 检索消失；启用 → 恢复。
	chunkID, rev := findChunk(t, client, baseURL, token1, docZ, "Zephyr-9317")
	doJSON(t, client, http.MethodPut, baseURL+"/api/v1/chunks/"+docZ+"/"+chunkID, token1,
		map[string]any{"is_enabled": false, "expected_revision": rev}, http.StatusOK, nil)
	require.Empty(t, search(token1, "Zephyr-9317", []string{kbA}, nil),
		"disabled chunk must disappear from retrieval")
	_, rev = findChunk(t, client, baseURL, token1, docZ, "Zephyr-9317")
	doJSON(t, client, http.MethodPut, baseURL+"/api/v1/chunks/"+docZ+"/"+chunkID, token1,
		map[string]any{"is_enabled": true, "expected_revision": rev}, http.StatusOK, nil)
	require.NotEmpty(t, search(token1, "Zephyr-9317", []string{kbA}, nil))

	// 9. 标签：给 docQ 打标签，tag_ids 过滤只命中 docQ。
	var tagResp struct {
		Success bool `json:"success"`
		Data    struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	doJSON(t, client, http.MethodPost, baseURL+"/api/v1/knowledge-bases/"+kbA+"/tags", token1,
		map[string]any{"name": "ops"}, http.StatusOK, &tagResp)
	tagID := tagResp.Data.ID
	require.NotEmpty(t, tagID)
	doJSON(t, client, http.MethodPut, baseURL+"/api/v1/knowledge/tags", token1,
		map[string]any{"kb_id": kbA, "knowledge_ids": []string{docQ}, "tag_ids": []string{tagID}},
		http.StatusOK, nil)
	require.Eventually(t, func() bool {
		hits := search(token1, "Quokka-5521", []string{kbA}, map[string]any{"tag_ids": []string{tagID}})
		return len(hits) > 0 && hits[0].KnowledgeID == docQ
	}, 30*time.Second, 500*time.Millisecond, "tag filter must return the tagged document")
	// 注意：上游对显式 tag scope 会把相似度阈值降为 0（explicit_scope_threshold_override），
	// 因此不相关查询也会返回已打标文档的全部 chunk；正确性断言是"只含已打标文档"。
	for _, h := range search(token1, "Zephyr-9317", []string{kbA}, map[string]any{"tag_ids": []string{tagID}}) {
		require.Equal(t, docQ, h.KnowledgeID, "untagged document must be excluded by tag filter")
	}

	// 10. 删除知识 → 检索不再命中（异步删除任务，轮询收敛）。
	doJSON(t, client, http.MethodDelete, baseURL+"/api/v1/knowledge/"+docQ, token1, nil, http.StatusOK, nil)
	require.Eventually(t, func() bool {
		return len(search(token1, "Quokka-5521", []string{kbA}, nil)) == 0
	}, 60*time.Second, 500*time.Millisecond, "deleted knowledge must disappear from retrieval")

	// 11. 重处理（删除旧索引 + 重新 embedding 写入）→ 恢复可检索。
	doJSON(t, client, http.MethodPost, baseURL+"/api/v1/knowledge/"+docZ+"/reparse", token1, nil, http.StatusOK, nil)
	waitKnowledgeIndexed(t, client, baseURL, token1, docZ, 90*time.Second)
	hits = search(token1, "Zephyr-9317", []string{kbA}, nil)
	require.NotEmpty(t, hits)
	require.Equal(t, docZ, hits[0].KnowledgeID)

	// 12. reuse_vectors 跨库移动：PR1 未实现可选接口 KnowledgeIndexMover，
	// 服务层必须在任何变更之前干净拒绝（ValidateKnowledgeIndexMove），
	// 源数据不受影响。此为 PR1 已知限制，PR_DESCRIPTION 如实披露。
	var moveResp struct {
		Success bool `json:"success"`
		Data    struct {
			TaskID string `json:"task_id"`
		} `json:"data"`
	}
	doJSON(t, client, http.MethodPost, baseURL+"/api/v1/knowledge/move", token1, map[string]any{
		"source_kb_id": kbA, "target_kb_id": kbA2,
		"knowledge_ids": []string{docZ}, "mode": "reuse_vectors",
	}, http.StatusOK, &moveResp)
	require.NotEmpty(t, moveResp.Data.TaskID)
	waitTaskProgressFailed(t, client,
		baseURL+"/api/v1/knowledge/move/progress/"+moveResp.Data.TaskID, token1,
		"does not support moving indices", 60*time.Second)
	hits = search(token1, "Zephyr-9317", []string{kbA}, nil)
	require.NotEmpty(t, hits, "rejected reuse_vectors move must leave source intact")
	require.Equal(t, docZ, hits[0].KnowledgeID)

	// 13. reparse 模式移动：删除源索引 + 目标库重新 embedding，全链路可用。
	doJSON(t, client, http.MethodPost, baseURL+"/api/v1/knowledge/move", token1, map[string]any{
		"source_kb_id": kbA, "target_kb_id": kbA2,
		"knowledge_ids": []string{docZ}, "mode": "reparse",
	}, http.StatusOK, &moveResp)
	require.NotEmpty(t, moveResp.Data.TaskID)
	waitTaskProgressCompleted(t, client,
		baseURL+"/api/v1/knowledge/move/progress/"+moveResp.Data.TaskID, token1, 90*time.Second)
	waitKnowledgeIndexed(t, client, baseURL, token1, docZ, 90*time.Second)
	hits = search(token1, "Zephyr-9317", []string{kbA2}, nil)
	var moved bool
	for _, h := range hits {
		if h.KnowledgeID == docZ {
			moved = true
			require.Contains(t, h.Content, "Zephyr-9317")
		}
	}
	require.True(t, moved, "reparse-moved knowledge must be retrievable in target KB")
	for _, h := range search(token1, "Zephyr-9317", []string{kbA}, nil) {
		require.NotEqual(t, docZ, h.KnowledgeID, "moved knowledge must leave the source KB index")
	}

	// 14. KB 复制：走 CopyIndices 真实链路（不重新 embedding）。
	var copyResp struct {
		Success bool `json:"success"`
		Data    struct {
			TaskID   string `json:"task_id"`
			TargetID string `json:"target_id"`
		} `json:"data"`
	}
	doJSON(t, client, http.MethodPost, baseURL+"/api/v1/knowledge-bases/copy", token1, map[string]any{
		"source_id": kbA2,
	}, http.StatusOK, &copyResp)
	require.NotEmpty(t, copyResp.Data.TargetID)
	waitTaskProgressCompleted(t, client,
		baseURL+"/api/v1/knowledge-bases/copy/progress/"+copyResp.Data.TaskID, token1, 90*time.Second)
	hits = search(token1, "Zephyr-9317", []string{copyResp.Data.TargetID}, nil)
	require.NotEmpty(t, hits, "copied KB must be retrievable via CopyIndices vectors")
	require.Contains(t, hits[0].Content, "Zephyr-9317")
}

func waitTaskProgressFailed(t *testing.T, client *http.Client, progressURL, token, wantErr string,
	timeout time.Duration,
) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var resp struct {
			Data struct {
				Status string `json:"status"`
				Error  string `json:"error"`
			} `json:"data"`
		}
		doJSON(t, client, http.MethodGet, progressURL, token, nil, http.StatusOK, &resp)
		switch resp.Data.Status {
		case "failed":
			require.Contains(t, resp.Data.Error, wantErr)
			return
		case "completed":
			t.Fatalf("task %s unexpectedly completed; PR1 must reject reuse_vectors move", progressURL)
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for task %s to fail", progressURL)
}

type searchHit struct {
	ID          string  `json:"id"`
	Content     string  `json:"content"`
	KnowledgeID string  `json:"knowledge_id"`
	Score       float64 `json:"score"`
}

func registerAndLogin(t *testing.T, client *http.Client, baseURL, username, email string) string {
	t.Helper()
	const password = "ClickHouseE2E!2026"
	doJSON(t, client, http.MethodPost, baseURL+"/api/v1/auth/register", "", map[string]any{
		"username": username, "email": email, "password": password,
	}, http.StatusCreated, nil)
	var loginResp struct {
		Success bool   `json:"success"`
		Token   string `json:"token"`
	}
	doJSON(t, client, http.MethodPost, baseURL+"/api/v1/auth/login", "", map[string]any{
		"email": email, "password": password,
	}, http.StatusOK, &loginResp)
	require.True(t, loginResp.Success)
	require.NotEmpty(t, loginResp.Token)
	return loginResp.Token
}

func createEmbedModel(t *testing.T, client *http.Client, baseURL, token, mockURL, name string) string {
	t.Helper()
	return createModel(t, client, baseURL, token, map[string]any{
		"name": name, "display_name": name, "type": "Embedding", "source": "remote",
		"parameters": map[string]any{
			"provider": "openai", "base_url": mockURL + "/v1", "api_key": "sk-e2e-local",
			"interfaces":           []string{"embeddings"},
			"embedding_parameters": map[string]any{"dimension": e2eDims},
		},
	})
}

func createChatModel(t *testing.T, client *http.Client, baseURL, token, mockURL, name string) string {
	t.Helper()
	return createModel(t, client, baseURL, token, map[string]any{
		"name": name, "display_name": name, "type": "KnowledgeQA", "source": "remote",
		"parameters": map[string]any{
			"provider": "openai", "base_url": mockURL + "/v1", "api_key": "sk-e2e-local",
			"interfaces": []string{"chat"},
		},
	})
}

func createModel(t *testing.T, client *http.Client, baseURL, token string, payload map[string]any) string {
	t.Helper()
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	doJSON(t, client, http.MethodPost, baseURL+"/api/v1/models", token, payload, http.StatusCreated, &resp)
	require.True(t, resp.Success)
	require.NotEmpty(t, resp.Data.ID)
	return resp.Data.ID
}

func createKB(t *testing.T, client *http.Client, baseURL, token, name, embedID, chatID string) string {
	t.Helper()
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	doJSON(t, client, http.MethodPost, baseURL+"/api/v1/knowledge-bases", token, map[string]any{
		"name": name, "embedding_model_id": embedID, "summary_model_id": chatID,
		"chunking_config": map[string]any{
			"chunk_size": 300, "chunk_overlap": 30, "separators": []string{"\n\n", "\n"},
		},
		"indexing_strategy": map[string]any{"vector_enabled": true},
	}, http.StatusCreated, &resp)
	require.NotEmpty(t, resp.Data.ID)
	return resp.Data.ID
}

func uploadMarkdown(t *testing.T, client *http.Client, baseURL, token, kbID, filename, content string) string {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = io.WriteString(part, content)
	require.NoError(t, err)
	require.NoError(t, mw.Close())
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		fmt.Sprintf("%s/api/v1/knowledge-bases/%s/knowledge/file", baseURL, kbID), &body)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equalf(t, http.StatusOK, resp.StatusCode, "upload status=%d body=%s", resp.StatusCode, string(raw))
	var out struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(raw, &out))
	require.NotEmpty(t, out.Data.ID)
	return out.Data.ID
}

func waitKnowledgeIndexed(t *testing.T, client *http.Client, baseURL, token, knowledgeID string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var resp struct {
			Data struct {
				ParseStatus  string `json:"parse_status"`
				ErrorMessage string `json:"error_message"`
			} `json:"data"`
		}
		doJSON(t, client, http.MethodGet, baseURL+"/api/v1/knowledge/"+knowledgeID, token, nil, http.StatusOK, &resp)
		switch resp.Data.ParseStatus {
		case "completed":
			return
		case "failed":
			t.Fatalf("document indexing failed: %s", resp.Data.ErrorMessage)
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for knowledge %s to finish indexing", knowledgeID)
}

func findChunk(t *testing.T, client *http.Client, baseURL, token, knowledgeID, marker string) (string, int) {
	t.Helper()
	var resp struct {
		Data []struct {
			ID              string `json:"id"`
			Content         string `json:"content"`
			ContentRevision int    `json:"content_revision"`
		} `json:"data"`
	}
	doJSON(t, client, http.MethodGet, baseURL+"/api/v1/chunks/"+knowledgeID+"?page_size=100", token,
		nil, http.StatusOK, &resp)
	for _, c := range resp.Data {
		if strings.Contains(c.Content, marker) {
			return c.ID, c.ContentRevision
		}
	}
	t.Fatalf("no chunk containing %q under knowledge %s", marker, knowledgeID)
	return "", 0
}

func waitTaskProgressCompleted(t *testing.T, client *http.Client, progressURL, token string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var resp struct {
			Data struct {
				Status   string `json:"status"`
				Progress int    `json:"progress"`
				Failed   int    `json:"failed"`
				Error    string `json:"error"`
			} `json:"data"`
		}
		doJSON(t, client, http.MethodGet, progressURL, token, nil, http.StatusOK, &resp)
		switch resp.Data.Status {
		case "completed":
			require.Zero(t, resp.Data.Failed, "task reported failed items: %s", resp.Data.Error)
			return
		case "failed":
			t.Fatalf("task %s failed: %s", progressURL, resp.Data.Error)
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for task %s", progressURL)
}

func waitForHealth(t *testing.T, client *http.Client, baseURL string, done <-chan struct{},
	waitErr func() error, logs *syncBuffer,
) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			t.Fatalf("WeKnora exited before becoming healthy (%v):\n%s", waitErr(), logs.String())
		default:
		}
		resp, err := client.Get(baseURL + "/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("WeKnora health check timed out:\n%s", logs.String())
}

func doJSON(t *testing.T, client *http.Client, method, u, token string, body any, wantStatus int, out any) {
	t.Helper()
	status, raw := doJSONRaw(t, client, method, u, token, body)
	require.Equalf(t, wantStatus, status, "%s %s returned %d: %s", method, u, status, string(raw))
	if out != nil {
		require.NoErrorf(t, json.Unmarshal(raw, out), "decode %s %s: %s", method, u, string(raw))
	}
}

func doJSONRaw(t *testing.T, client *http.Client, method, u, token string, body any) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, u, reader)
	require.NoError(t, err)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, raw
}
