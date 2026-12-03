package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	pgindex "github.com/Tencent/WeKnora/internal/application/repository/retriever/postgres"
	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/datasource/connector/gitlab"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/requirementimpact"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestGitLabWorkbookDesktopSyncPG(t *testing.T) {
	dsn, dir := os.Getenv("WEKNORA_WORKBOOK_TEST_DSN"), os.Getenv("WEKNORA_WORKBOOK_TEST_SAMPLES")
	socket := os.Getenv("WEKNORA_WORKBOOK_TEST_REDIS_SOCKET")
	if dsn == "" || dir == "" || socket == "" {
		t.Skip("requires isolated PostgreSQL schema, disposable Redis socket and workbook samples")
	}
	t.Setenv("AUTO_MIGRATE", "false")
	t.Setenv("NEO4J_ENABLE", "true")
	t.Setenv("RETRIEVE_DRIVER", "postgres")
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	secutils.ResetSSRFWhitelistForTest()
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, err)
		return data
	}
	b1, b2, c1, c2 := read("B_背包_曹.xlsx"), read("B_背包_曹-改.xlsx"), read("C_充值返利.xlsx"), read("C_充值返利-改.xlsx")
	good1, good2 := read("valid-original.xlsx"), read("valid-changed.xlsx")
	bAdded, bDeleted := read("prd-add.xlsx"), read("prd-delete.xlsx")
	cfg := &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)}
	admin, err := gorm.Open(postgres.Open(dsn), cfg)
	require.NoError(t, err)
	schema := "workbook_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	defer func() {
		require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
		conn, _ := admin.DB()
		_ = conn.Close()
	}()
	db, err := gorm.Open(postgres.Open(dsn+" search_path="+schema+",public"), cfg)
	require.NoError(t, err)
	observer, err := gorm.Open(postgres.Open(dsn+" search_path="+schema+",public"), cfg)
	require.NoError(t, err)
	defer func() {
		for _, d := range []*gorm.DB{db, observer} {
			conn, _ := d.DB()
			_ = conn.Close()
		}
	}()
	require.NoError(t, db.AutoMigrate(&types.Tenant{}, &types.KnowledgeBase{}, &types.Knowledge{}, &types.Chunk{}, &types.KnowledgeTagRelation{}, &types.DataSource{}, &types.SyncLog{}, &types.TaskPendingOp{}))
	require.NoError(t, requirementimpact.NewStore(db).AutoMigrate())
	require.NoError(t, db.Exec(`CREATE TABLE embeddings (LIKE public.embeddings INCLUDING ALL)`).Error)
	tenant := types.Tenant{ID: 1, Name: "workbook-sync-test"}
	require.NoError(t, db.Create(&tenant).Error)
	kb := types.KnowledgeBase{ID: uuid.NewString(), TenantID: 1, Name: "isolated workbook test", Type: types.KnowledgeBaseTypeDocument, EmbeddingModelID: uuid.NewString(), IndexingStrategy: types.DefaultIndexingStrategy()}
	kb.IndexingStrategy.WikiEnabled = true
	kb.IndexingStrategy.GraphEnabled = true
	kb.ExtractConfig = &types.ExtractConfig{Enabled: true}
	require.NoError(t, db.Create(&kb).Error)
	type version struct {
		commit, changed string
		prd, config     []byte
	}
	versions := []version{{"c1", "", b1, c1}, {"c2", "config", b2, c2}, {"c3", "config", b2, good1}, {"c4", "config", b2, good2}, {"c5", "config", b2, c2}, {"c6", "prd", bAdded, c2}, {"c7", "prd", bDeleted, c2}}
	current := versions[0]
	var fixtureMu sync.Mutex
	var downloads []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixtureMu.Lock()
		defer fixtureMu.Unlock()
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/projects/1457"):
			fmt.Fprint(w, `{"id":1457,"name":"sample","default_branch":"main"}`)
		case strings.Contains(p, "/commits/"):
			fmt.Fprintf(w, `{"id":%q}`, current.commit)
		case strings.HasSuffix(p, "/compare"):
			fmt.Fprint(w, `{"diffs":[{"old_path":"项目总纲/requirement.xlsx","new_path":"项目总纲/requirement.xlsx"}`)
			if current.changed == "config" {
				fmt.Fprint(w, `,{"old_path":"项目配置表/override.xlsx","new_path":"项目配置表/override.xlsx"}`)
			}
			fmt.Fprint(w, `,{"old_path":"策划文档/out.xlsx","new_path":"策划文档/out.xlsx"}]}`)
		case strings.HasSuffix(p, "/tree"):
			switch r.URL.Query().Get("path") {
			case "项目总纲":
				fmt.Fprint(w, `[{"type":"blob","path":"项目总纲/requirement.xlsx"}]`)
			case "项目配置表":
				fmt.Fprint(w, `[{"type":"blob","path":"项目配置表/override.xlsx"}]`)
			case "":
				fmt.Fprint(w, `[{"type":"tree","path":"项目总纲"},{"type":"tree","path":"项目配置表"},{"type":"tree","path":"策划文档"}]`)
			default:
				t.Errorf("unexpected tree scan: %q", r.URL.Query().Get("path"))
				http.NotFound(w, r)
			}
		case strings.HasSuffix(p, "/raw"):
			downloads = append(downloads, p)
			if strings.Contains(p, "requirement.xlsx") {
				_, _ = w.Write(current.prd)
			} else if strings.Contains(p, "override.xlsx") {
				_, _ = w.Write(current.config)
			} else {
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	config := types.DataSourceConfig{Type: types.ConnectorTypeGitLab, Credentials: map[string]any{"base_url": server.URL, "access_token": "fake-test"}, Settings: map[string]any{"projects": []any{map[string]any{"project_id": "1457", "ref": "main", "paths": []string{"项目总纲", "项目配置表"}, "path_types": map[string]string{"项目总纲": "requirement", "项目配置表": "config"}}}}}
	raw, err := config.ToJSON()
	require.NoError(t, err)
	ds := types.DataSource{TenantID: 1, KnowledgeBaseID: kb.ID, Name: "isolated samples", Type: types.ConnectorTypeGitLab, Config: raw}
	dsRepo := repository.NewDataSourceRepository(db)
	require.NoError(t, dsRepo.Create(context.Background(), &ds))
	redisOpt := asynq.RedisClientOpt{Network: "unix", Addr: socket}
	queue := asynq.NewClient(redisOpt)
	defer queue.Close()
	require.NoError(t, queue.Ping())
	inspector := asynq.NewInspector(redisOpt)
	defer inspector.Close()
	existingQueues, err := inspector.Queues()
	require.NoError(t, err)
	require.Empty(t, existingQueues, "use a fresh, disposable Redis instance")
	kbService := &gitLabWorkbookTestKB{&workbookTestKBLookup{db: db}}
	emb := &workbookTestEmbedder{id: kb.EmbeddingModelID, dims: 1024}
	ks := &knowledgeService{workbookDB: db, task: queue, repo: repository.NewKnowledgeRepository(db), kbService: kbService, chunkRepo: repository.NewChunkRepository(db),
		fileSvc: filesvc.NewLocalFileService(t.TempDir(), ""), modelService: &workbookTestModels{models: map[string]*workbookTestEmbedder{kb.EmbeddingModelID: emb}}}
	registry := datasource.NewConnectorRegistry()
	require.NoError(t, registry.Register(gitlab.NewConnector()))
	svc := NewDataSourceService(dsRepo, repository.NewSyncLogRepository(db), ks, kbService, queue, registry, nil, repository.NewTenantRepository(db), &workbookTestTags{}, nil)
	// Keep the production enqueue options, but accelerate retries for the sample run.
	worker := asynq.NewServer(redisOpt, asynq.Config{
		Queues: map[string]int{types.QueueSync: 1}, Concurrency: 1,
		TaskCheckInterval: 50 * time.Millisecond, DelayedTaskCheckInterval: 100 * time.Millisecond,
		RetryDelayFunc: func(int, error, *asynq.Task) time.Duration { return 0 },
	})
	mux := asynq.NewServeMux()
	mux.HandleFunc(types.TypeDataSourceSync, svc.ProcessSync)
	require.NoError(t, worker.Start(mux))
	defer worker.Shutdown()
	post := NewKnowledgePostProcessService(ks.repo, kbService, nil, ks.chunkRepo, queue,
		repository.NewTaskPendingOpsRepository(db), nil, nil, &workbookTestGraph{})
	// Observe the real queue boundary and run the real orchestrator explicitly;
	// do not run model/Neo4j workers in this fixture.
	var postCount int
	drainPost := func() {
		tasks, err := inspector.ListPendingTasks(types.QueuePostProcess)
		if err == asynq.ErrQueueNotFound {
			return
		}
		require.NoError(t, err)
		for _, queued := range tasks {
			var payload types.KnowledgePostProcessPayload
			require.NoError(t, json.Unmarshal(queued.Payload, &payload))
			var k types.Knowledge
			require.NoError(t, observer.Where("id = ?", payload.KnowledgeID).Take(&k).Error)
			require.Equal(t, "requirement.xlsx", k.FileName)
			require.NoError(t, post.Handle(context.Background(), asynq.NewTask(queued.Type, queued.Payload)))
			var op types.TaskPendingOp
			require.NoError(t, observer.Where("task_type = ? AND dedup_key = ?", types.TypeWikiIngest, k.ID).Take(&op).Error)
			graphs, err := inspector.ListPendingTasks(types.QueueGraph, asynq.PageSize(100))
			require.NoError(t, err)
			require.NotEmpty(t, graphs)
			for _, task := range graphs {
				var p types.ExtractChunkPayload
				require.NoError(t, json.Unmarshal(task.Payload, &p))
				require.Equal(t, k.ID, p.KnowledgeID)
				require.NoError(t, inspector.DeleteTask(task.Queue, task.ID))
			}
			// Stub worker completion; assertions above inspect real PostgreSQL and Redis state.
			require.NoError(t, db.Delete(&op).Error)
			require.NoError(t, db.Model(&k).Updates(map[string]any{"parse_status": types.ParseStatusCompleted, "pending_subtasks_count": 0}).Error)
			require.NoError(t, inspector.DeleteTask(queued.Queue, queued.ID))
			postCount++
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	run := func(v version, wantFailed int) {
		t.Helper()
		fixtureMu.Lock()
		current = v
		fixtureMu.Unlock()
		log, err := svc.ManualSync(ctx, ds.ID)
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			q, err := inspector.GetQueueInfo(types.QueueSync)
			return err == nil && q.Pending+q.Active+q.Scheduled+q.Retry+q.Aggregating == 0
		}, 25*time.Second, 50*time.Millisecond, "Redis sync task must reach terminal state")
		drainPost()
		var final types.SyncLog
		require.NoError(t, observer.Where("id = ?", log.ID).Take(&final).Error)
		result, err := final.ParseResult()
		require.NoError(t, err)
		require.NotNil(t, result)
		t.Logf("commit=%s batch=%s status=%s counts=%+v", v.commit, log.ID, final.Status, result)
		require.NotNil(t, final.FinishedAt)
		require.Equal(t, wantFailed, result.Failed)
		if wantFailed > 0 {
			require.NotEmpty(t, result.Errors)
			require.Contains(t, result.Errors[0].Message, "业务主键重复")
		} else {
			require.Equal(t, types.SyncLogStatusSuccess, final.Status)
		}
	}
	type joined struct {
		Sheet, ChunkID, Content string
		VectorID                int64
	}
	index := func(name string) []joined {
		t.Helper()
		var rows []joined
		require.NoError(t, observer.Raw(`SELECT c.source_locators::jsonb->0->>'sheet' AS sheet, c.id AS chunk_id, e.id AS vector_id, c.content FROM chunks c JOIN embeddings e ON e.chunk_id=c.id JOIN knowledges k ON k.id=c.knowledge_id WHERE k.file_name=? AND c.deleted_at IS NULL AND k.deleted_at IS NULL ORDER BY c.chunk_index`, name).Scan(&rows).Error)
		return rows
	}
	bySheet := func(rows []joined, sheet string) []joined {
		var out []joined
		for _, r := range rows {
			if r.Sheet == sheet {
				out = append(out, r)
			}
		}
		return out
	}
	exact := func() map[string]requirementimpact.ConfigRow {
		t.Helper()
		var rows []requirementimpact.ConfigRow
		require.NoError(t, observer.Where("tenant_id = 1 AND knowledge_base_id = ? AND table_name = '返利'", kb.ID).Find(&rows).Error)
		out := map[string]requirementimpact.ConfigRow{}
		for _, r := range rows {
			out[r.RowID] = r
		}
		return out
	}
	run(versions[0], 1)
	require.Empty(t, exact())
	first := index("requirement.xlsx")
	require.NotEmpty(t, bySheet(first, "背包"))
	run(versions[1], 1)
	second := index("requirement.xlsx")
	require.NotEmpty(t, second)
	require.NotEqual(t, bySheet(first, "背包"), bySheet(second, "背包"))
	require.Equal(t, bySheet(first, "Sheet2"), bySheet(second, "Sheet2"))
	run(versions[2], 0)
	before := exact()
	require.NotEmpty(t, before)
	headers := index("override.xlsx")
	require.NotEmpty(t, headers)
	run(versions[3], 0)
	after := exact()
	require.Equal(t, before["9100001"], after["9100001"])
	require.NotEqual(t, before["9100002"].ValuesJSON, after["9100002"].ValuesJSON)
	require.Contains(t, after["9100002"].ValuesJSON, "777777")
	require.NotContains(t, after, "9100003")
	require.Contains(t, after, "9100004")
	require.Equal(t, headers, index("override.xlsx"))
	for _, row := range headers {
		require.NotContains(t, row.Content, "777777")
		require.Contains(t, row.Content, "充值金额")
	}
	run(versions[4], 1)
	require.Equal(t, after, exact())
	require.Equal(t, headers, index("override.xlsx"))
	// A deliberately rejected revision does not move the cursor; later diff still selects only the changed PRD.
	run(versions[5], 0)
	added := index("requirement.xlsx")
	removed := bySheet(added, "Sheet2")
	require.NotEmpty(t, removed)
	run(versions[6], 0)
	require.Equal(t, 4, postCount, "only the four distinct PRD versions enqueue enrichment")
	third := index("requirement.xlsx")
	require.Equal(t, bySheet(added, "背包"), bySheet(third, "背包"))
	for _, old := range removed {
		var count int64
		require.NoError(t, observer.Raw("SELECT (SELECT count(*) FROM chunks WHERE id=?) + (SELECT count(*) FROM embeddings WHERE id=?)", old.ChunkID, old.VectorID).Scan(&count).Error)
		require.Zero(t, count)
	}
	require.Empty(t, bySheet(third, "Sheet2"))
	fixtureMu.Lock()
	downloaded := append([]string(nil), downloads...)
	fixtureMu.Unlock()
	for _, p := range downloaded {
		require.NotContains(t, p, "out.xlsx")
	}
	q, err := emb.Embed(ctx, "充值金额")
	require.NoError(t, err)
	hits, err := pgindex.NewPostgresRetrieveEngineRepository(observer).Retrieve(ctx, types.RetrieveParams{RetrieverType: types.VectorRetrieverType, KnowledgeBaseIDs: []string{kb.ID}, Embedding: q, TopK: 20, Threshold: -1})
	require.NoError(t, err)
	rawHits, err := json.Marshal(hits)
	require.NoError(t, err)
	require.Contains(t, string(rawHits), "充值金额")
	require.NotContains(t, string(rawHits), "777777")
	t.Logf("independent PostgreSQL readback: PRD chunks/vectors %d→%d→%d, config descriptors %d, rows %d→%d", len(first), len(second), len(third), len(headers), len(before), len(after))
}

type gitLabWorkbookTestKB struct{ *workbookTestKBLookup }

func (s *gitLabWorkbookTestKB) GetKnowledgeBaseByIDOnly(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	return s.GetKnowledgeBaseByID(ctx, id)
}

type workbookTestEmbedder struct {
	embedding.Embedder
	mu        sync.Mutex
	id        string
	dims      int
	failNextN int
}

func (e *workbookTestEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	vecs, err := e.BatchEmbed(context.Background(), []string{text})
	if err != nil {
		return nil, err
	}
	return vecs[0], nil
}

func (e *workbookTestEmbedder) BatchEmbed(_ context.Context, texts []string) ([][]float32, error) {
	e.mu.Lock()
	if e.failNextN > 0 {
		e.failNextN--
		e.mu.Unlock()
		return nil, errors.New("429 rate limit from embedding provider")
	}
	e.mu.Unlock()
	out := make([][]float32, len(texts))
	for i, text := range texts {
		vec := make([]float32, e.dims)
		tokens := strings.Fields(strings.ToLower(text))
		if len(tokens) == 0 {
			vec[0] = 1
			out[i] = vec
			continue
		}
		for _, tok := range tokens {
			h := fnv.New32a()
			_, _ = h.Write([]byte(tok))
			slot := int(h.Sum32()) % e.dims
			vec[slot] += 1
		}
		out[i] = vec
	}
	return out, nil
}

func (e *workbookTestEmbedder) BatchEmbedWithPool(
	ctx context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	return e.BatchEmbed(ctx, texts)
}

func (e *workbookTestEmbedder) GetModelName() string { return e.id }
func (e *workbookTestEmbedder) GetModelID() string   { return e.id }
func (e *workbookTestEmbedder) GetDimensions() int   { return e.dims }

type workbookTestModels struct {
	interfaces.ModelService
	models map[string]*workbookTestEmbedder
}

func (m *workbookTestModels) GetEmbeddingModel(_ context.Context, modelID string) (embedding.Embedder, error) {
	emb, ok := m.models[modelID]
	if !ok || emb == nil {
		return nil, fmt.Errorf("embedding model %q not found", modelID)
	}
	return emb, nil
}

type workbookTestGraph struct {
	interfaces.RetrieveGraphRepository
	deleted []types.NameSpace
}

func (g *workbookTestGraph) DelGraph(_ context.Context, ns []types.NameSpace) error {
	g.deleted = append(g.deleted, ns...)
	return nil
}

type workbookTestKBLookup struct {
	interfaces.KnowledgeBaseService
	db *gorm.DB
}

func (s *workbookTestKBLookup) GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	var kb types.KnowledgeBase
	if err := s.db.WithContext(ctx).Where("id = ?", id).First(&kb).Error; err != nil {
		return nil, err
	}
	return &kb, nil
}

type workbookTestTags struct {
	interfaces.KnowledgeTagService
	ctx context.Context
}

func (s *workbookTestTags) FindOrCreateTagByName(
	ctx context.Context,
	_ string,
	_ string,
) (*types.KnowledgeTag, error) {
	s.ctx = ctx
	return nil, nil
}
