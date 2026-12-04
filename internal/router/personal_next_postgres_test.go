//go:build sqlite_fts5

package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	pgdriver "github.com/Tencent/WeKnora/internal/application/repository/retriever/postgres"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/config"
	projectdb "github.com/Tencent/WeKnora/internal/database"
	"github.com/Tencent/WeKnora/internal/mcpserver"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/testutil/feishulegacy"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func (s documentTestMembers) ListByUser(ctx context.Context, user string) ([]*types.TenantMember, error) {
	return s.repo.ListByUser(ctx, user)
}

type independentPortalPostgresEngine struct {
	engine        access.DocumentRetriever
	nonComparable []string
}

type countedPortalCandidateEngine struct {
	mu     sync.Mutex
	engine access.DocumentRetriever
	calls  atomic.Int32
	gate   <-chan struct{}
}

func (e *countedPortalCandidateEngine) EngineType() types.RetrieverEngineType {
	return types.PostgresRetrieverEngineType
}

func (e *countedPortalCandidateEngine) Retrieve(
	ctx context.Context, p types.RetrieveParams,
) ([]*types.RetrieveResult, error) {
	e.mu.Lock()
	engine, gate := e.engine, e.gate
	e.mu.Unlock()
	e.calls.Add(1)
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	} else {
		timer := time.NewTimer(150 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return engine.Retrieve(ctx, p)
}

func (e *countedPortalCandidateEngine) setGate(gate <-chan struct{}) {
	e.mu.Lock()
	e.gate = gate
	e.mu.Unlock()
}

type countedPortalCandidateChunks struct {
	interfaces.ChunkRepository
	reads atomic.Int32
}

func (c *countedPortalCandidateChunks) GetChunkByID(
	ctx context.Context, tenant uint64, id string,
) (*types.Chunk, error) {
	c.reads.Add(1)
	return c.ChunkRepository.GetChunkByID(ctx, tenant, id)
}

func (e independentPortalPostgresEngine) EngineType() types.RetrieverEngineType {
	return e.engine.EngineType()
}

func (e independentPortalPostgresEngine) Retrieve(
	ctx context.Context, params types.RetrieveParams,
) ([]*types.RetrieveResult, error) {
	return e.engine.Retrieve(ctx, params)
}

func TestV1NextPostgresAuthenticatedEightToolsDynamicAndHold(t *testing.T) {
	dsn := feishulegacy.PrivateDSN(t)
	cwd, e := os.Getwd()
	require.NoError(t, e)
	require.NoError(t, os.Chdir(filepath.Join(cwd, "../..")))
	e = projectdb.RunMigrations(dsn)
	require.NoError(t, os.Chdir(cwd))
	require.NoError(t, e)
	db, e := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, e)
	pool, e := db.DB()
	require.NoError(t, e)
	defer pool.Close()
	f := fixture.Seed(t, db)
	f.PreparePublished(t)
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases
 (id,name,tenant_id,embedding_model_id,summary_model_id,type)
 SELECT 'public-batch','PUBLIC_BATCH',tenant_id,embedding_model_id,summary_model_id,type
 FROM knowledge_bases WHERE id='public-kb'`).Error)
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "public-batch-doc", TenantID: 99, KnowledgeBaseID: "public-batch", Title: "PUBLIC_BATCH",
		FileName: "public-batch.txt", Type: "manual", ParseStatus: types.ParseStatusCompleted,
		EnableStatus: "enabled", Channel: "web",
	}).Error)
	require.NoError(t, db.Create(&types.Chunk{
		ID: "public-batch-chunk", TenantID: 99, KnowledgeBaseID: "public-batch", KnowledgeID: "public-batch-doc",
		Content: "PUBLIC_BATCH auth-type heart-interval", ChunkType: "text", IsEnabled: true,
	}).Error)
	types.EnableLegacyReadGuards(db)
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("n", 32))
	var revokeDuringEmbedding atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		encoded, _ := json.Marshal(body)
		require.NotContains(t, string(encoded), fixture.Canary)
		require.NotContains(t, string(encoded), "HELD_CANARY")
		if strings.Contains(string(encoded), "REVOKE_DURING_QUERY") &&
			revokeDuringEmbedding.CompareAndSwap(false, true) {
			require.NoError(
				t,
				db.Exec(`UPDATE data_sources SET legacy_access_state='revoked' WHERE id='during-revoke'`).Error,
			)
		}
		vector := make([]float32, 1024)
		vector[0] = 1
		w.Header().Set("Content-Type", "application/json")
		require.NoError(
			t,
			json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"index": 0, "embedding": vector}}}),
		)
	}))
	defer upstream.Close()
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	secutils.ResetSSRFWhitelistForTest()
	defer secutils.ResetSSRFWhitelistForTest()
	for _, m := range []struct {
		id     string
		tenant uint64
	}{{"synthetic", 99}, {"model-public-two", 1}, {"model-private-home", 1}} {
		require.NoError(
			t,
			db.Create(
				&types.Model{
					ID:       m.id,
					TenantID: m.tenant,
					Name:     "synthetic-1024",
					Type:     types.ModelTypeEmbedding,
					Source:   types.ModelSourceRemote,
					Status:   types.ModelStatusActive,
					Parameters: types.ModelParameters{
						BaseURL:             upstream.URL + "/v1",
						Provider:            "openai",
						EmbeddingParameters: types.EmbeddingParameters{Dimension: 1024},
					},
				},
			).Error,
		)
	}
	require.NoError(
		t,
		db.Exec(
			`UPDATE tenants SET retriever_engines='[{"retriever_type":"keywords","retriever_engine_type":"postgres"},{"retriever_type":"vector","retriever_engine_type":"postgres"}]' WHERE id IN(1,99)`,
		).Error,
	)
	driver := pgdriver.NewPostgresRetrieveEngineRepository(db)
	registry := retriever.NewRetrieveEngineRegistry(nil, nil)
	require.NoError(
		t,
		registry.Register(retriever.NewKVHybridRetrieveEngine(driver, types.PostgresRetrieverEngineType)),
	)
	var chunks []*types.Chunk
	require.NoError(t, db.Where("knowledge_id IN ?", []string{
		"public-doc", "public-two-doc", "private-home-doc", "public-batch-doc",
	}).Find(&chunks).Error)
	vector := make([]float32, 1024)
	vector[0] = 1
	for _, c := range chunks {
		require.NoError(
			t,
			driver.Save(
				context.Background(),
				&types.IndexInfo{
					SourceID:        c.ID,
					SourceType:      types.ChunkSourceType,
					ChunkID:         c.ID,
					KnowledgeID:     c.KnowledgeID,
					KnowledgeBaseID: c.KnowledgeBaseID,
					Content:         c.Content,
					IsEnabled:       true,
				},
				map[string]any{"embedding": map[string][]float32{c.ID: vector}},
			),
		)
	}
	// More than TopK stale index bodies precede the live vector row by ID.
	// Authorization must reject them before each KB's final candidate limit.
	require.NoError(t, db.Exec(`INSERT INTO embeddings
 (id,source_id,source_type,chunk_id,knowledge_id,knowledge_base_id,content,dimension,is_enabled,embedding)
 SELECT -1000+n,'stale-batch-'||n,e.source_type,e.chunk_id,e.knowledge_id,e.knowledge_base_id,
 repeat('PUBLIC ',20),e.dimension,true,e.embedding
 FROM embeddings e CROSS JOIN generate_series(1,200) n WHERE e.source_id='public-batch-chunk'`).Error)
	var groupedKeywords, groupedVectors atomic.Int32
	require.NoError(t, db.Callback().Row().Before("gorm:row").Register("observe_portal_batch", func(tx *gorm.DB) {
		sql := tx.Statement.SQL.String()
		if strings.Contains(sql, "scopes(kb)") {
			if strings.Contains(sql, "portal_vector_candidates") {
				groupedVectors.Add(1)
			} else if strings.Contains(sql, "WITH lexical AS MATERIALIZED") {
				groupedKeywords.Add(1)
			}
		}
	}))
	keys := service.NewTenantAPIKeyService(repository.NewTenantAPIKeyRepository(db))
	require.NoError(
		t,
		db.Exec(
			"SELECT setval(pg_get_serial_sequence('tenant_api_keys','id'),(SELECT max(id)FROM tenant_api_keys))",
		).Error,
	)
	create := func(user string, tenant uint64, mode string) *interfaces.TenantAPIKeyCreateResult {
		key, e := keys.CreateAPIKey(
			context.Background(),
			interfaces.TenantAPIKeyCreateRequest{
				PersonalScopeMode: mode,
				ScopeType:         types.APIKeyScopeUserMCP,
				OwnerUserID:       user,
				Name:              "synthetic new personal",
				Capabilities:      []string{"retrieve", "enterprise_retrieve"},
				TenantScopes:      []types.APIKeyTenantScope{{TenantID: tenant, KBScopeMode: types.APIKeyKBScopeAll}},
			},
		)
		require.NoError(t, e)
		return key
	}
	a, b, old := create("A", 1, "dynamic_all"), create("B", 99, "dynamic_all"), create("A", 1, "fixed")
	on := true
	cfg := &config.Config{
		Tenant:      &config.TenantConfig{EnableRBAC: &on},
		PersonalMCP: &config.PersonalMCPConfig{Enabled: true, PolicyReference: "SYNTHETIC_NEXT"},
	}
	members := documentTestMembers{repo: repository.NewTenantMemberRepository(db)}
	s := service.NewPortalPersonalKnowledge(
		cfg,
		db,
		members,
		repository.NewTenantAPIKeyRepository(db),
		repository.NewKnowledgeBaseRepository(db),
		repository.NewTenantRepository(db),
		repository.NewKnowledgeRepository(db),
		repository.NewChunkRepository(db),
		service.NewModelService(
			repository.NewModelRepository(db),
			repository.NewKnowledgeBaseRepository(db),
			nil,
			nil,
			nil,
			nil,
		),
		registry,
		nil,
		nil,
		nil,
	)
	g := gin.New()
	g.Use(legacyReadScopeMiddleware(repository.NewKnowledgeRepository(db)))
	personal := mcpserver.NewConfiguredPersonalServer(cfg, s)
	usage := &personalConcurrencyUsage{}
	personal.SetUsageRecorder(usage)
	RegisterPersonalMCPRoutes(
		g,
		personal,
		documentTestTenants{repo: repository.NewTenantRepository(db)},
		documentTestUsers{repo: repository.NewUserRepository(db)},
		members,
		keys,
		cfg,
	)
	rpc := func(key, method string, args any) (int, string) {
		payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": args})
		r := httptest.NewRequest("POST", "/api/v1/mcp/personal", bytes.NewReader(payload))
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		require.NotContains(t, w.Body.String(), fixture.Canary)
		return w.Code, w.Body.String()
	}
	call := func(key, name string, args any) (int, string) {
		return rpc(key, "tools/call", map[string]any{"name": name, "arguments": args})
	}
	status, body := rpc(a.Token, "tools/list", map[string]any{})
	require.Equal(t, 200, status, body)
	catalogBody := body
	require.Contains(t, body, `"name":"search_documents"`)
	for _, selection := range []any{nil, []string{}} {
		status, body = call(a.Token, "search_documents", map[string]any{
			"query": "PUBLIC", "knowledge_base_ids": selection, "limit": 20,
		})
		require.Equal(t, 200, status, body)
		require.NotContains(t, body, "isError")
		require.Contains(t, body, "public-doc")
		require.Contains(t, body, "public-two-doc")
		require.Contains(t, body, "structuredContent")
	}
	_, body = call(a.Token, "search_documents", map[string]any{"query": "public-doc.txt"})
	require.Contains(t, body, "public-doc")
	_, body = call(a.Token, "search_documents", map[string]any{"query": "%"})
	require.Contains(t, body, `documents\":[]`)
	for _, name := range []string{"wiki_search", "wiki_read_page", "wiki_index", "search_knowledge", "read_document", "list_documents", "grep_chunks", "list_knowledge_bases"} {
		require.Contains(t, catalogBody, `"name":"`+name+`"`)
	}
	t.Run("metadata_contract", func(t *testing.T) { verifyPersonalMetadataProtocol(t, db, g, a.Token) })
	// Actual PG/ParadeDB BM25, vectors, hybrid and grep serve uploaded content
	// under platform permissions even when the upstream source is held.
	require.NoError(
		t,
		db.Exec(
			`INSERT INTO data_sources(id,tenant_id,knowledge_base_id,name,type,config,status,legacy_access_state)VALUES('held',99,'public-kb','synthetic held','feishu','{}','active','hold')`,
		).Error,
	)
	for _, mode := range []string{"keyword", "semantic", "hybrid", "grep"} {
		name := "search_knowledge"
		if mode == "grep" {
			name = "grep_chunks"
		}
		status, body = call(a.Token, name, map[string]any{"query": "PUBLIC", "mode": mode, "limit": 30})
		require.Equal(t, 200, status, body)
		require.Contains(t, body, "public-two-doc")
		require.Contains(t, body, `knowledge_id\":\"public-doc`)
		require.Contains(t, body, "public-batch-doc")
		require.Contains(t, body, "complete")
	}
	require.Positive(t, groupedKeywords.Load(), "exercise the real grouped BM25 SQL")
	require.Positive(t, groupedVectors.Load(), "exercise the real grouped exact-vector SQL")
	args := map[string]any{"query": "PUBLIC", "mode": "hybrid", "limit": 30}
	_, groupedBody := call(a.Token, "search_knowledge", args)
	factory := s.Engine
	s.Engine = func(ctx context.Context, d access.PortalKBDescriptor) (access.DocumentRetriever, error) {
		engine, err := factory(ctx, d)
		return independentPortalPostgresEngine{engine: engine}, err
	}
	_, independentBody := call(a.Token, "search_knowledge", args)
	s.Engine = factory
	var groupedValue, independentValue map[string]any
	require.NoError(t, json.Unmarshal([]byte(groupedBody), &groupedValue))
	require.NoError(t, json.Unmarshal([]byte(independentBody), &independentValue))
	require.Equal(t, independentValue, groupedValue,
		"real grouped BM25/vector results and RRF scores must equal per-KB execution")
	t.Run("grouped_vector_preserves_each_kb_topk", func(t *testing.T) {
		require.NoError(t, db.Exec(`INSERT INTO chunks
 (id,tenant_id,knowledge_base_id,knowledge_id,content,chunk_type,is_enabled,chunk_index,start_at,end_at)
 SELECT c.id||'-equivalent-'||n,c.tenant_id,c.knowledge_base_id,c.knowledge_id,c.content,
 'text',true,n,0,length(c.content)
 FROM chunks c CROSS JOIN generate_series(1,120)n
 WHERE c.id IN('public-doc-chunk','public-batch-chunk')`).Error)
		require.NoError(t, db.Exec(`INSERT INTO embeddings
 (source_id,source_type,chunk_id,knowledge_id,knowledge_base_id,content,dimension,is_enabled,embedding)
 SELECT c.id,0,c.id,c.knowledge_id,c.knowledge_base_id,c.content,1024,true,e.embedding
 FROM chunks c CROSS JOIN (SELECT embedding FROM embeddings WHERE source_id='public-doc-chunk')e
 WHERE c.id LIKE '%-equivalent-%'`).Error)
		defer func() {
			s.Engine = factory
			require.NoError(t, db.Exec("DELETE FROM embeddings WHERE source_id LIKE '%-equivalent-%'").Error)
			require.NoError(t, db.Exec("DELETE FROM chunks WHERE id LIKE '%-equivalent-%'").Error)
		}()
		for _, mode := range []string{"semantic", "hybrid"} {
			args := map[string]any{
				"query": "PUBLIC", "mode": mode, "limit": 30,
				"knowledge_base_ids": []string{"public-kb", "public-batch"},
			}
			s.Engine = factory
			_, grouped := call(a.Token, "search_knowledge", args)
			s.Engine = func(ctx context.Context, d access.PortalKBDescriptor) (access.DocumentRetriever, error) {
				engine, err := factory(ctx, d)
				return independentPortalPostgresEngine{engine: engine}, err
			}
			_, independent := call(a.Token, "search_knowledge", args)
			require.Contains(t, independent, `knowledge_id\":\"public-doc`)
			require.Contains(t, independent, "public-batch-doc")
			var actual, expected map[string]any
			require.NoError(t, json.Unmarshal([]byte(grouped), &actual))
			require.NoError(t, json.Unmarshal([]byte(independent), &expected))
			require.Equal(t, expected, actual, "more than 100 live candidates per KB must survive the real Retriever")
		}
	})
	t.Run("inflight_candidates_real_sql_isolation_and_revocation", func(t *testing.T) {
		factory, originalChunks := s.Engine, s.Chunks
		defer func() { s.Engine = factory; s.Chunks = originalChunks }()
		observed := &countedPortalCandidateEngine{}
		reader := &countedPortalCandidateChunks{ChunkRepository: originalChunks}
		s.Chunks = reader
		s.Engine = func(ctx context.Context, d access.PortalKBDescriptor) (access.DocumentRetriever, error) {
			engine, err := factory(ctx, d)
			if err != nil {
				return nil, err
			}
			observed.mu.Lock()
			observed.engine = engine
			observed.mu.Unlock()
			return observed, nil
		}
		args := map[string]any{
			"query": "PUBLIC", "mode": "hybrid", "limit": 2,
			"knowledge_base_ids": []string{"public-kb", "public-batch"},
		}
		_, baseline := call(a.Token, "search_knowledge", args)
		require.Contains(t, baseline, `"status":"complete"`)
		perform := func(token string, arguments map[string]any, ctx context.Context) *httptest.ResponseRecorder {
			payload, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0", "id": 1, "method": "tools/call",
				"params": map[string]any{"name": "search_knowledge", "arguments": arguments},
			})
			r := httptest.NewRequest("POST", "/api/v1/mcp/personal", bytes.NewReader(payload)).WithContext(ctx)
			r.Header.Set("Authorization", "Bearer "+token)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			w := httptest.NewRecorder()
			g.ServeHTTP(w, r)
			return w
		}
		pair := func(tokens [2]string, queries [2]string) []*httptest.ResponseRecorder {
			out := make(chan *httptest.ResponseRecorder, 2)
			for i := range 2 {
				go func(i int) {
					input := map[string]any{}
					for k, v := range args {
						input[k] = v
					}
					input["query"] = queries[i]
					out <- perform(tokens[i], input, context.Background())
				}(i)
			}
			return []*httptest.ResponseRecorder{<-out, <-out}
		}
		observed.calls.Store(0)
		reader.reads.Store(0)
		groupedKeywords.Store(0)
		groupedVectors.Store(0)
		for _, reply := range pair([2]string{a.Token, a.Token}, [2]string{"PUBLIC", "PUBLIC"}) {
			require.Equal(t, 200, reply.Code)
			var actual, expected map[string]any
			require.NoError(t, json.Unmarshal(reply.Body.Bytes(), &actual))
			require.NoError(t, json.Unmarshal([]byte(baseline), &expected))
			require.Equal(t, expected, actual, "independent canonical bodies and exact RRF must match")
		}
		require.EqualValues(t, 2, observed.calls.Load(), "one real BM25 and one vector computation for both requests")
		require.EqualValues(t, 1, groupedKeywords.Load())
		require.EqualValues(t, 1, groupedVectors.Load())
		require.GreaterOrEqual(t, reader.reads.Load(), int32(4),
			"each request must read its own final canonical chunks")
		a2 := create("A", 1, "dynamic_all")
		for _, tokens := range [][2]string{{a.Token, a2.Token}, {a.Token, b.Token}} {
			observed.calls.Store(0)
			for _, reply := range pair(tokens, [2]string{"PUBLIC", "PUBLIC"}) {
				require.Contains(t, reply.Body.String(), `"status":"complete"`)
			}
			require.EqualValues(t, 4, observed.calls.Load(), "different users and keys cannot share SQL")
		}
		observed.calls.Store(0)
		for _, reply := range pair([2]string{a.Token, a.Token}, [2]string{"PUBLIC", "PUBLIC DIFFERENT"}) {
			require.Contains(t, reply.Body.String(), `"status":"complete"`)
		}
		require.EqualValues(t, 4, observed.calls.Load(), "different source queries cannot share SQL")
		// A physical key incarnation change must isolate even equal effective
		// permissions; ordinary last-used writes must not revoke either request.
		gate := make(chan struct{})
		observed.setGate(gate)
		observed.calls.Store(0)
		out := make(chan *httptest.ResponseRecorder, 2)
		go func() { out <- perform(a.Token, args, context.Background()) }()
		require.Eventually(t, func() bool { return observed.calls.Load() == 1 }, time.Second, time.Millisecond)
		require.NoError(t, db.Exec("UPDATE tenant_api_keys SET last_used_at=last_used_at WHERE id=?",
			a.APIKey.ID).Error)
		go func() { out <- perform(a.Token, args, context.Background()) }()
		require.Eventually(t, func() bool { return observed.calls.Load() == 2 }, time.Second, time.Millisecond)
		close(gate)
		for range 2 {
			reply := <-out
			require.Contains(t, reply.Body.String(), `"status":"complete"`)
		}
		require.EqualValues(t, 4, observed.calls.Load(), "different permission incarnations must not coalesce")
		// Revoke a separate key with both requests in flight. Existing output
		// fences, not a shared snapshot, must withhold every document body.
		revoked := create("A", 1, "dynamic_all")
		_, _ = call(revoked.Token, "search_knowledge", args)
		gate = make(chan struct{})
		observed.setGate(gate)
		observed.calls.Store(0)
		go func() { out <- perform(revoked.Token, args, context.Background()) }()
		go func() { out <- perform(revoked.Token, args, context.Background()) }()
		require.Eventually(t, func() bool { return observed.calls.Load() > 0 }, time.Second, time.Millisecond)
		require.NoError(t, keys.(interfaces.UserMCPAPIKeyService).
			RevokeUserMCPAPIKey(context.Background(), "A", revoked.APIKey.ID))
		close(gate)
		for range 2 {
			reply := <-out
			require.NotContains(t, reply.Body.String(), `"status":"complete"`)
			require.NotContains(t, reply.Body.String(), "PUBLIC_BATCH auth-type heart-interval")
		}
	})
	if os.Getenv("KNOWHUB_MCP_FULLSCOPE_LOAD") == "1" {
		exerciseFullScopePostgresLoad(t, g, db, create)
	}
	// A real PostgreSQL keyword result survives an independent model outage.
	embed := s.Embed
	s.Embed = func(context.Context, access.PortalKBDescriptor, string) ([]float32, error) {
		return nil, errors.New("synthetic private provider diagnostic")
	}
	_, body = call(a.Token, "search_knowledge", map[string]any{"query": "PUBLIC", "mode": "hybrid"})
	require.Contains(t, body, "partial")
	require.Contains(t, body, "public-two-doc")
	require.NotContains(t, body, "private provider diagnostic")
	s.Embed = embed
	status, body = call(a.Token, "read_document", map[string]any{"knowledge_id": "public-doc"})
	require.Equal(t, 200, status, body)
	require.NotContains(t, body, "isError")
	require.Contains(t, body, "public-doc")
	status, body = call(a.Token, "read_document", map[string]any{"knowledge_id": "public-two-doc"})
	require.Equal(t, 200, status, body)
	require.NotContains(t, body, "isError")
	require.Contains(t, body, "public-two-doc")
	// Local content policy does not grant access to another workspace.
	require.NoError(t, db.Exec("INSERT INTO tenants(id,name,business)VALUES(7,'new-private','synthetic')").Error)
	require.NoError(
		t,
		db.Exec(
			"INSERT INTO knowledge_bases(id,tenant_id,name,type,embedding_model_id,summary_model_id)VALUES('next-private',7,'new private','document','synthetic','synthetic')",
		).Error,
	)
	require.NoError(
		t,
		db.Create(
			&types.Knowledge{
				ID:              "next-private-doc",
				TenantID:        7,
				KnowledgeBaseID: "next-private",
				Type:            "file",
				Title:           "private A only",
				ParseStatus:     types.ParseStatusCompleted,
				EnableStatus:    "enabled",
			},
		).Error,
	)
	require.NoError(
		t,
		db.Create(
			&types.Chunk{
				ID:              "next-private-chunk",
				TenantID:        7,
				KnowledgeBaseID: "next-private",
				KnowledgeID:     "next-private-doc",
				Content:         "private A only",
				ChunkType:       "text",
				IsEnabled:       true,
			},
		).Error,
	)
	for _, key := range []string{a.Token, b.Token, old.Token} {
		_, body = call(key, "read_document", map[string]any{"knowledge_id": "next-private-doc"})
		require.Contains(t, body, "isError")
	}
	require.NoError(
		t,
		db.Exec("INSERT INTO tenant_members(user_id,tenant_id,role,status)VALUES('A',7,'viewer','active')").Error,
	)
	_, body = call(a.Token, "read_document", map[string]any{"knowledge_id": "next-private-doc"})
	require.NotContains(t, body, "isError")
	require.Contains(t, body, "private A only")
	_, body = call(a.Token, "search_documents", map[string]any{"query": "private A only"})
	require.Contains(t, body, "next-private-doc")
	for _, key := range []string{b.Token, old.Token} {
		_, body = call(key, "search_documents", map[string]any{"query": "private A only"})
		require.NotContains(t, body, "next-private-doc")
		_, body = call(key, "read_document", map[string]any{"knowledge_id": "next-private-doc"})
		require.Contains(t, body, "isError")
	}
	require.NoError(t, db.Exec("UPDATE tenant_members SET status='inactive' WHERE user_id='A' AND tenant_id=7").Error)
	_, body = call(a.Token, "search_documents", map[string]any{"query": "private A only"})
	require.NotContains(t, body, "next-private-doc")
	_, body = call(a.Token, "read_document", map[string]any{"knowledge_id": "next-private-doc"})
	require.Contains(t, body, "isError")
	pages := repository.NewWikiPageRepository(db)
	proof, e := repository.BeginWikiMCPGeneration(context.Background(), pages, "public-two")
	require.NoError(t, e)
	page := &types.WikiPage{
		ID:              "next-wiki",
		TenantID:        1,
		KnowledgeBaseID: "public-two",
		Slug:            "concept/verified",
		Title:           "verified concept",
		Content:         "verified ordinary wiki",
		PageType:        types.WikiPageTypeConcept,
		Status:          types.WikiPageStatusPublished,
		SourceRefs:      types.StringArray{"public-two-doc|title"},
		Version:         1,
	}
	require.NoError(t, pages.Create(proof, page))
	for _, tool := range []string{"wiki_search", "wiki_read_page", "wiki_index"} {
		args := map[string]any{"query": "verified", "slug": "concept/verified", "knowledge_base_id": "public-two"}
		status, body = call(a.Token, tool, args)
		require.Equal(t, 200, status, body)
		require.NotContains(t, body, "isError")
		require.Contains(t, body, "concept/verified")
	}
	exercisePersonalMCPConcurrency(t, g, s, a.Token, b.Token, db, usage)
	var indexes int64
	require.NoError(t, db.Table("wiki_pages").Where("page_type='index'").Count(&indexes).Error)
	require.Zero(t, indexes)
	require.NoError(
		t,
		db.Exec("UPDATE chunks SET content='changed without timestamp' WHERE knowledge_id='public-two-doc'").Error,
	)
	_, body = call(
		a.Token,
		"wiki_read_page",
		map[string]any{"slug": "concept/verified", "knowledge_base_id": "public-two"},
	)
	require.Contains(t, body, "isError")
	require.NotContains(t, body, "verified ordinary wiki")
	// Finish the stale-content case before testing source-state changes.
	require.NoError(t, db.Exec(`UPDATE chunks SET content='PUBLIC_M5_APPROVED-public-two'
WHERE knowledge_id='public-two-doc'`).Error)
	// A connector state change during a real model call does not revoke
	// platform content access. Actual key revocation below still takes effect.
	require.NoError(
		t,
		db.Exec(
			`INSERT INTO data_sources(id,tenant_id,knowledge_base_id,name,type,config,status,legacy_access_state)VALUES('during-revoke',1,'public-two','synthetic concurrent revoke','feishu','{}','active','active')`,
		).Error,
	)
	_, body = call(
		a.Token,
		"search_knowledge",
		map[string]any{"query": "REVOKE_DURING_QUERY", "mode": "semantic", "limit": 30},
	)
	require.True(t, revokeDuringEmbedding.Load())
	require.NotContains(t, body, "isError")
	require.Contains(t, body, "private-home")
	require.Contains(t, body, "complete")
	require.Contains(t, body, `knowledge_id\":\"public-two-doc`)

	t.Run("platform_disabled_user_rejects_warmed_personal_keys", func(t *testing.T) {
		userRepo := repository.NewUserRepository(db)
		require.NoError(
			t,
			userRepo.CreateUser(
				context.Background(),
				&types.User{
					ID:            "platform-status-admin",
					Username:      "platform-status-admin",
					Email:         "platform-status-admin@example.test",
					IsActive:      true,
					IsSystemAdmin: true,
				},
			),
		)
		statusStore := userRepo.(interface {
			SetUserActive(context.Context, string, string, bool) (*types.User, error)
		})
		fixed := create("A", 1, "fixed")
		for _, token := range []string{a.Token, fixed.Token} {
			status, _ := rpc(token, "tools/list", map[string]any{})
			require.Equal(t, 200, status)
		}
		var before int64
		require.NoError(t, db.Model(&types.Knowledge{}).Count(&before).Error)
		employee, err := userRepo.GetUserByID(context.Background(), "A")
		require.NoError(t, err)
		mutation := context.WithValue(context.Background(), types.PlatformUserExpectedVersionKey{}, employee.UpdatedAt)
		disabled, err := statusStore.SetUserActive(mutation, "A", "platform-status-admin", false)
		require.NoError(t, err)
		for _, token := range []string{a.Token, fixed.Token} {
			for _, tool := range []string{"search_knowledge", "read_document", "add_content"} {
				status, body := call(
					token,
					tool,
					map[string]any{"query": "PUBLIC", "knowledge_id": "public-doc", "content": "must not be written"},
				)
				require.Equal(t, 401, status, body)
			}
		}
		status, body := call(b.Token, "read_document", map[string]any{"knowledge_id": "public-doc"})
		require.Equal(t, 200, status, body)
		require.NotContains(t, body, "isError")
		var after int64
		require.NoError(t, db.Model(&types.Knowledge{}).Count(&after).Error)
		require.Equal(t, before, after)
		restore := context.WithValue(context.Background(), types.PlatformUserExpectedVersionKey{}, disabled.UpdatedAt)
		_, err = statusStore.SetUserActive(restore, "A", "platform-status-admin", true)
		require.NoError(t, err)
		status, _ = rpc(a.Token, "tools/list", map[string]any{})
		require.Equal(t, 200, status)
	})
	require.NoError(
		t,
		keys.(interfaces.UserMCPAPIKeyService).RevokeUserMCPAPIKey(context.Background(), "A", a.APIKey.ID),
	)
	status, _ = rpc(a.Token, "tools/list", map[string]any{})
	require.Equal(t, 401, status)
}
