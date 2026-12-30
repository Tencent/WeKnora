// clickhouse_e2e_async_test.go 验证 Redis + Asynq 异步任务链路下的
// ClickHouse 端到端闭环：上传 →（异步 worker）解析/切片/Embedding/写入
// ClickHouse → 检索命中 → 删除 → 检索消失，并注入"前两次 Embedding 调用
// 返回 500"来证明失败重试后任务收敛为 completed 且 ClickHouse 无残留。
//
// 与 clickhouse_e2e_test.go（无 Redis、同步任务执行器）互补：本文件覆盖
// 生产部署形态（REDIS_ADDR 配置后任务经 asynq 队列由 worker 进程内消费）。
//
// 门控：CLICKHOUSE_TEST_ADDR、E2E_PG_DSN、E2E_REDIS_ADDR 任一未设置则
// 整体 skip；默认 CI 不依赖 Redis。使用 REDIS_DB=15 隔离队列键空间。
//
// 本地运行（S2.5 实验环境）：
//
//	CLICKHOUSE_TEST_ADDR=localhost:29000 CLICKHOUSE_TEST_USER=exp \
//	CLICKHOUSE_TEST_PASSWORD=exp_pass \
//	E2E_PG_DSN='postgres://postgres:postgres123%21%40%23@localhost:5432/WeKnora?sslmode=disable' \
//	E2E_REDIS_ADDR=localhost:6379 \
//	go test -count=1 -timeout 900s -run TestClickHouseEndToEndAsyncChain ./tests/clickhouse_e2e/
package clickhouse_e2e_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// startFlakyEmbedServer 是确定性 Embedding mock 的故障注入版：
// 前 failFirst 次 /v1/embeddings 调用返回 500，其余调用与主 E2E 的
// mock 完全一致。返回服务器与累计调用计数（重试证据）。
func startFlakyEmbedServer(t *testing.T, failFirst int) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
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
		if int(calls.Add(1)) <= failFirst {
			http.Error(w, "injected transient upstream failure", http.StatusInternalServerError)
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
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-e2e-async", "object": "chat.completion", "created": time.Now().Unix(),
			"choices": []map[string]any{{
				"index": 0, "finish_reason": "stop",
				"message": map[string]string{"role": "assistant", "content": "mock summary"},
			}},
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &calls
}

// waitKnowledgeIndexedAfterRetries 轮询 parse_status 直到 completed。
// 与 waitKnowledgeIndexed 的区别：failed 不立即判死，而是继续等待 asynq
// 重试把任务重新驱动到 completed（超时才失败）。
func waitKnowledgeIndexedAfterRetries(t *testing.T, client *http.Client, baseURL, token,
	knowledgeID string, timeout time.Duration,
) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	lastStatus := ""
	for time.Now().Before(deadline) {
		var resp struct {
			Data struct {
				ParseStatus  string `json:"parse_status"`
				ErrorMessage string `json:"error_message"`
			} `json:"data"`
		}
		doJSON(t, client, http.MethodGet, baseURL+"/api/v1/knowledge/"+knowledgeID, token,
			nil, http.StatusOK, &resp)
		lastStatus = resp.Data.ParseStatus
		if lastStatus == "completed" {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for knowledge %s to reach completed via asynq retries (last status: %s)",
		knowledgeID, lastStatus)
}

func TestClickHouseEndToEndAsyncChain(t *testing.T) {
	redisAddr := os.Getenv("E2E_REDIS_ADDR")
	if redisAddr == "" || os.Getenv("CLICKHOUSE_TEST_ADDR") == "" || os.Getenv("E2E_PG_DSN") == "" {
		t.Skip("E2E_REDIS_ADDR / CLICKHOUSE_TEST_ADDR / E2E_PG_DSN not set; " +
			"skipping ClickHouse async (Redis + Asynq) end-to-end test")
	}
	pgHost, pgPort, pgUser, pgPass := setupDatabases(t)

	// 前两次 Embedding 调用必失败：任务必须经 asynq 重试才能收敛。
	const injectedFailures = 2
	mockSrv, embedCalls := startFlakyEmbedServer(t, injectedFailures)

	repoRoot := findRepoRoot(t)
	workDir := t.TempDir()
	require.NoError(t, os.Symlink(filepath.Join(repoRoot, "config"), filepath.Join(workDir, "config")))
	require.NoError(t, os.Symlink(filepath.Join(repoRoot, "migrations"), filepath.Join(workDir, "migrations")))

	binPath := filepath.Join(workDir, "WeKnora-e2e-async")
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
		// 与同步版 E2E 的唯一差异：配置 Redis 后任务经 asynq 队列异步执行。
		"REDIS_ADDR="+redisAddr,
		"REDIS_DB=15",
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
	done := make(chan struct{})
	var waitErr error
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
			t.Logf("WeKnora async server logs:\n%s", serverLogs.String())
		}
	})

	client := &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{Proxy: nil}}
	waitForHealth(t, client, baseURL, done, func() error { return waitErr }, &serverLogs)

	token := registerAndLogin(t, client, baseURL, "ch-e2e-async", "async@example.com")
	embedID := createEmbedModel(t, client, baseURL, token, mockSrv.URL, "e2e-embed-async")
	chatID := createChatModel(t, client, baseURL, token, mockSrv.URL, "e2e-chat-async")
	kbID := createKB(t, client, baseURL, token, "CH E2E ASYNC KB", embedID, chatID)

	// 1. 上传 → asynq 异步任务：解析/切片/Embedding/写入 ClickHouse。
	// 前 injectedFailures 次 Embedding 调用被注入 500，任务必须靠重试收敛。
	const doc = "# Async Pipeline\n\nZephyr-9317 traversed the asynq worker path end to end."
	docID := uploadMarkdown(t, client, baseURL, token, kbID, "async.md", doc)
	waitKnowledgeIndexedAfterRetries(t, client, baseURL, token, docID, 180*time.Second)
	require.Greaterf(t, int(embedCalls.Load()), injectedFailures,
		"asynq retry must re-invoke the embedding model after the injected failures")

	// 2. 检索命中：异步写入的向量在 ClickHouse 中可查，正文完整。
	var resp struct {
		Success bool        `json:"success"`
		Data    []searchHit `json:"data"`
	}
	doJSON(t, client, http.MethodPost, baseURL+"/api/v1/knowledge-search", token, map[string]any{
		"query": "Zephyr-9317", "knowledge_base_ids": []string{kbID},
		"match_count": 10, "vector_threshold": 0.01,
		"disable_keywords_match": true, "rerank": map[string]any{"enabled": false},
	}, http.StatusOK, &resp)
	require.True(t, resp.Success)
	require.NotEmpty(t, resp.Data, "async-indexed chunk must be retrievable")
	require.Equal(t, docID, resp.Data[0].KnowledgeID)
	require.Contains(t, resp.Data[0].Content, "Zephyr-9317")

	// 3. 删除 → 异步删除任务收敛后检索不再命中（ClickHouse mutation 可见）。
	doJSON(t, client, http.MethodDelete, baseURL+"/api/v1/knowledge/"+docID, token, nil, http.StatusOK, nil)
	require.Eventually(t, func() bool {
		var after struct {
			Data []searchHit `json:"data"`
		}
		doJSON(t, client, http.MethodPost, baseURL+"/api/v1/knowledge-search", token, map[string]any{
			"query": "Zephyr-9317", "knowledge_base_ids": []string{kbID},
			"match_count": 10, "vector_threshold": 0.01,
			"disable_keywords_match": true, "rerank": map[string]any{"enabled": false},
		}, http.StatusOK, &after)
		return len(after.Data) == 0
	}, 90*time.Second, 1*time.Second, "deleted knowledge must disappear from retrieval via the async path")
}
