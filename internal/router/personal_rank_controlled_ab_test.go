package router

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	pgretrieve "github.com/Tencent/WeKnora/internal/application/repository/retriever/postgres"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/mcpserver"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/perftrace"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/go-viper/mapstructure/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/panjf2000/ants/v2"
	"github.com/spf13/viper"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlog "gorm.io/gorm/logger"
)

type controlledSQLCounts struct {
	mu      sync.Mutex
	Queries map[string]int `json:"queries"`
	Errors  int            `json:"errors"`
	Total   int            `json:"total"`
}

func (c *controlledSQLCounts) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Queries, c.Errors, c.Total = map[string]int{}, 0, 0
}

func (c *controlledSQLCounts) record(sql string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	category := controlledSQLCategory(sql)
	c.Queries[category]++
	c.Total++
	if err != nil {
		c.Errors++
	}
}

func TestControlledSQLTraceConcurrentCounts(t *testing.T) {
	counts := &controlledSQLCounts{}
	counts.reset()
	var pending sync.WaitGroup
	for i := 0; i < 100; i++ {
		pending.Go(func() {
			counts.record("SELECT paradedb.score(id) FROM embeddings WHERE content ||| ?", nil)
			counts.record("SELECT embedding <=> ? FROM embeddings", context.DeadlineExceeded)
			counts.record("SELECT id FROM knowledge_bases", nil)
		})
	}
	pending.Wait()
	if counts.Total != 300 || counts.Errors != 100 || counts.Queries["bm25"] != 100 ||
		counts.Queries["vector"] != 100 || counts.Queries["other"] != 100 {
		t.Fatal("concurrent completed-query counts were lost or misclassified")
	}
	counts.reset()
	if counts.Total != 0 || counts.Errors != 0 || len(counts.Queries) != 0 {
		t.Fatal("preflight counts were not excluded")
	}
}

type controlledRankDBLogger struct {
	gormlog.Interface
	counts *controlledSQLCounts
}

func (l controlledRankDBLogger) Trace(
	ctx context.Context, started time.Time, statement func() (string, int64), err error,
) {
	if l.counts != nil {
		sql, _ := statement()
		l.counts.record(sql, err)
	}
	if err != nil {
		state := "unknown"
		if coded, ok := err.(interface{ SQLState() string }); ok {
			state = coded.SQLState()
		}
		sql, _ := statement()
		fmt.Printf("CONTROLLED_RANK_AB_DB_ERROR: type=%T state=%s statement_sha256=%x\n",
			err, state, sha256.Sum256([]byte(sql)))
	}
	l.Interface.Trace(ctx, started, statement, err)
}

// This opt-in operator harness starts no listener, worker or scheduler. Its
// credentials arrive only on stdin when the compiled test is run deliberately.
// Normal CI skips it. Both variants use the real MCP route, authentication,
// admission, source/KB/key fences and unchanged 30-second request budget.
func TestControlledPersonalRankAB(t *testing.T) {
	if os.Getenv("CONTROLLED_PERSONAL_RANK_AB") != "1" {
		t.Skip("requires explicit operator invocation and protected stdin credentials")
	}
	var input struct {
		DSN, Key, YAML, RuntimeSHA      string
		Comparison                      string
		SQLTraceOnly                    bool
		ReadPhaseFacts                  bool
		ReadPhaseFactsProductionDefault bool
		FailureReplayIsolated           bool
		SQLStackMode                    string
		Env                             map[string]string
		ExpectedKBs                     []string
		ResultLimit                     int
		Cases                           []struct {
			ID, Question, Tool string
			Arguments          map[string]any
		}
	}
	if json.NewDecoder(io.LimitReader(os.Stdin, 4<<20)).Decode(&input) != nil {
		t.Fatal("invalid controlled input")
	}
	if input.Comparison == "" {
		input.Comparison = "ranking"
	}
	if input.Comparison != "ranking" && input.Comparison != "technical_api_routes" &&
		input.Comparison != "failure_replay" {
		t.Fatal("unsupported controlled comparison")
	}
	if input.SQLTraceOnly && (input.Comparison != "ranking" || len(input.Cases) != 1) {
		t.Fatal("SQL trace requires one unchanged Hybrid question per isolated invocation")
	}
	if input.Comparison == "failure_replay" && !input.ReadPhaseFactsProductionDefault {
		t.Fatal("failure replay must retain production read-phase defaults")
	}
	for _, item := range input.Cases {
		if input.Comparison == "failure_replay" && !controlledFailureReplayTool(item.Tool) {
			t.Fatal("failure replay accepts explicit read-only tools only")
		}
		if input.Comparison == "technical_api_routes" &&
			(item.Tool != "read_document" || len(item.Arguments) == 0) {
			t.Fatal("technical projection comparison permits only normal explicit document reads")
		}
		if input.Comparison == "ranking" && (item.Tool != "" || len(item.Arguments) != 0) {
			t.Fatal("ranking retains its frozen hybrid-only protocol")
		}
	}
	if input.ResultLimit == 0 {
		input.ResultLimit = 10
	}
	if input.ResultLimit != 10 && input.ResultLimit != 30 {
		t.Fatal("only the original limit or explicitly diagnostic limit is supported")
	}
	dsn, err := url.Parse(input.DSN)
	if err != nil {
		t.Fatal("invalid controlled database connection")
	}
	verifiedTLS := dsn.Query().Get("sslmode") == "verify-full" && dsn.Query().Get("sslrootcert") != ""
	// The production application uses its existing private Docker network for
	// PostgreSQL, while the external audit gateway uses verified TLS and a
	// restricted audit role. The operator must attest the exact application
	// network before enabling this private-only transport. It changes no HBA
	// rule, database privilege, public listener, or production TLS setting.
	sameAppNetwork := os.Getenv("CONTROLLED_PRIVATE_APPLICATION_NETWORK") == "1" &&
		dsn.Hostname() == "postgres" && dsn.Port() == "5432" && dsn.Query().Get("sslmode") == "disable"
	if !verifiedTLS && !sameAppNetwork || dsn.Query().Get("default_transaction_read_only") != "on" ||
		len(input.Cases) > 6 || len(input.ExpectedKBs) != 71 {
		t.Fatal("read-only verified transport and frozen complete-scope preconditions required")
	}
	for name, value := range input.Env {
		if name == "SYSTEM_AES_KEY" || name == "RETRIEVE_DRIVER" || name == "WEKNORA_MODEL_MAX_CONCURRENCY" ||
			name == "WEKNORA_VERIFY_SSL" || strings.HasPrefix(name, "PERSONAL_MCP_") ||
			strings.HasPrefix(name, "FEISHU_") || strings.HasPrefix(name, "KNOWHUB_") ||
			strings.HasPrefix(name, "SOURCEID_") || strings.HasPrefix(name, "MODEL_") {
			t.Setenv(name, value)
		}
	}
	v := viper.New()
	v.SetConfigType("yaml")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	v.SetDefault("personal_mcp.compatible_global_ranks", false)
	v.SetDefault("personal_mcp.technical_api_routes", false)
	yaml := os.Expand(input.YAML, func(name string) string {
		if value, ok := input.Env[name]; ok {
			return value
		}
		return "${" + name + "}"
	})
	var cfg config.Config
	if v.ReadConfig(strings.NewReader(yaml)) != nil ||
		v.Unmarshal(&cfg, func(dc *mapstructure.DecoderConfig) { dc.TagName = "yaml" }) != nil ||
		cfg.PersonalMCP == nil || !cfg.PersonalMCP.Enabled || cfg.PersonalMCP.PolicyReference == "" {
		t.Fatal("actual approved deployment MCP configuration required")
	}
	counts := &controlledSQLCounts{}
	counts.reset()
	var traceCounts *controlledSQLCounts
	if input.SQLTraceOnly {
		traceCounts = counts
	}
	if input.SQLStackMode != "" && input.SQLStackMode != "first" &&
		input.SQLStackMode != "none" && input.SQLStackMode != "legacy_each" {
		t.Fatal("unsupported SQL stack observer mode")
	}
	driverCounts := &controlledDriverSQLCounts{stackMode: input.SQLStackMode}
	var diagnosticDB *sql.DB
	dialect := postgres.Open(input.DSN)
	if input.SQLTraceOnly {
		connectionConfig, parseErr := pgx.ParseConfig(input.DSN)
		if parseErr != nil {
			t.Fatal("read-only driver configuration unavailable")
		}
		connectionConfig.Tracer = driverCounts
		diagnosticDB = sql.OpenDB(controlledSQLConnector{
			Connector: stdlib.GetConnector(*connectionConfig), counts: driverCounts,
		})
		dialect = postgres.New(postgres.Config{Conn: diagnosticDB})
	}
	db, err := gorm.Open(dialect, &gorm.Config{
		Logger: controlledRankDBLogger{Interface: gormlog.Default.LogMode(gormlog.Silent), counts: traceCounts},
	})
	if err != nil {
		if diagnosticDB != nil {
			_ = diagnosticDB.Close()
		}
		t.Fatal("read-only database connection unavailable")
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal("read-only database pool unavailable")
	}
	t.Cleanup(func() {
		if conn.Close() != nil {
			t.Error("read-only database pool did not close cleanly")
		}
	})
	conn.SetMaxOpenConns(10)
	var readOnly string
	if db.Raw("SHOW default_transaction_read_only").Scan(&readOnly).Error != nil || readOnly != "on" {
		t.Fatal("database connections must default to read only")
	}
	var concreteStores int64
	if db.Table("knowledge_bases").Where("id IN ? AND vector_store_id IS NOT NULL AND vector_store_id<>''",
		input.ExpectedKBs).Count(&concreteStores).Error != nil || concreteStores != 0 {
		t.Fatal("this harness cannot substitute an environment engine for a concrete store binding")
	}
	db = types.EnablePrivateKBGuards(types.EnableLegacyReadGuards(db))
	tenants := service.NewTenantService(repository.NewTenantRepository(db), repository.NewStorageBackendRepository(db))
	userRepo := repository.NewUserRepository(db)
	members := service.NewTenantMemberService(repository.NewTenantMemberRepository(db), nil, userRepo, nil)
	users := service.NewUserService(&cfg, userRepo, nil, tenants, members, nil)
	keyRepo := repository.NewTenantAPIKeyRepository(db)
	keys := service.NewTenantAPIKeyService(keyRepo)
	kbs := repository.NewKnowledgeBaseRepository(db)
	pool, err := ants.NewPool(1)
	if err != nil {
		t.Fatal("embedding worker initialization failed")
	}
	defer pool.Release()
	models := service.NewModelService(repository.NewModelRepository(db), kbs, nil, nil,
		embedding.NewBatchEmbedder(pool), tenants)
	registry := retriever.NewRetrieveEngineRegistry(nil, nil)
	if registry.Register(retriever.NewKVHybridRetrieveEngine(
		pgretrieve.NewPostgresRetrieveEngineRepository(db), types.PostgresRetrieverEngineType)) != nil {
		t.Fatal("normal PostgreSQL engine initialization failed")
	}
	variants := []bool{false, true}
	if input.Comparison == "failure_replay" {
		// Diagnostic replay retains the actual configuration, not a candidate
		// algorithm or the two-arm frozen ranking protocol.
		variants = []bool{cfg.PersonalMCP.CompatibleGlobalRanks}
	}
	if input.SQLTraceOnly {
		if !cfg.PersonalMCP.CompatibleGlobalRanks {
			t.Fatal("current-configuration SQL trace requires the verified enabled ranking configuration")
		}
		variants = []bool{true}
	}
	for _, candidate := range variants {
		if input.Comparison == "ranking" {
			cfg.PersonalMCP.CompatibleGlobalRanks = candidate
		} else if input.Comparison == "technical_api_routes" {
			cfg.PersonalMCP.TechnicalAPIRoutes = candidate
		}
		portal := service.NewPortalPersonalKnowledge(&cfg, db, members, keyRepo, kbs,
			repository.NewTenantRepository(db), repository.NewKnowledgeRepository(db),
			repository.NewChunkRepository(db), models, registry, nil, nil, nil)
		if portal == nil {
			t.Fatal("normal personal knowledge constructor rejected the configuration")
		}
		embed := portal.Embed
		portal.Embed = func(ctx context.Context, d access.PortalKBDescriptor, query string) ([]float32, error) {
			vector, err := embed(ctx, d, query)
			if err != nil {
				fmt.Printf("CONTROLLED_RANK_AB_EMBED_ERROR: type=%T forbidden=%t\n", err, err == access.ErrForbidden)
			}
			return vector, err
		}
		engine := gin.New()
		engine.Use(legacyReadScopeMiddleware(tenants))
		var observedFailure *perftrace.FailureDetail
		engine.Use(func(c *gin.Context) {
			c.Next()
			if failure, ok := perftrace.FailureFromContext(c.Request.Context()); ok {
				observedFailure = &failure
			}
		})
		RegisterPersonalMCPRoutes(engine, mcpserver.NewConfiguredPersonalServer(&cfg, portal),
			tenants, users, members, keys, &cfg)
		rpcPath := "/api/v1/mcp/personal"
		if input.Comparison == "technical_api_routes" ||
			input.Comparison == "failure_replay" && input.FailureReplayIsolated {
			// The compatibility endpoint deliberately retains its old result
			// contract. Output-policy comparisons must use the actual isolated
			// boundary selected by the production Portal proxy.
			rpcPath = "/internal/mcp/isolated/personal"
		}
		rpc := func(key, method string, params any) (int, json.RawMessage) {
			observedFailure = nil
			raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
			req := httptest.NewRequest(http.MethodPost, rpcPath, bytes.NewReader(raw))
			if !input.ReadPhaseFactsProductionDefault {
				if input.ReadPhaseFacts {
					req = req.WithContext(access.WithPortalReadFactReuse(req.Context()))
				} else {
					req = req.WithContext(access.WithoutPortalReadFactReuse(req.Context()))
				}
			}
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			reply := httptest.NewRecorder()
			engine.ServeHTTP(reply, req)
			return reply.Code, append(json.RawMessage(nil), reply.Body.Bytes()...)
		}
		if code, _ := rpc("", "initialize", nil); code != http.StatusUnauthorized {
			t.Fatal("unauthenticated MCP request was not rejected")
		}
		if code, _ := rpc(input.Key, "initialize", map[string]any{
			"protocolVersion": "2024-11-05", "capabilities": map[string]any{},
			"clientInfo": map[string]any{"name": "knowhub-controlled-rank-ab", "version": "1"},
		}); code != http.StatusOK {
			t.Fatal("normal MCP initialization failed")
		}
		code, directory := rpc(input.Key, "tools/call", map[string]any{
			"name": "list_knowledge_bases", "arguments": map[string]any{},
		})
		var envelope struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
				IsError bool `json:"isError"`
			} `json:"result"`
		}
		var actual []struct {
			ID string `json:"id"`
		}
		if code != http.StatusOK || json.Unmarshal(directory, &envelope) != nil || envelope.Result.IsError ||
			len(envelope.Result.Content) != 1 {
			t.Fatal("normal MCP scope enumeration failed")
		}
		if json.Unmarshal([]byte(envelope.Result.Content[0].Text), &actual) != nil {
			t.Fatal("normal MCP scope enumeration failed")
		}
		ids := make([]string, len(actual))
		for i, kb := range actual {
			ids[i] = kb.ID
		}
		slices.Sort(ids)
		slices.Sort(input.ExpectedKBs)
		if !slices.Equal(ids, input.ExpectedKBs) {
			t.Fatal("normal authentication resolved a different knowledge scope")
		}
		preflight, _ := json.Marshal(map[string]any{
			"candidate": candidate, "unauthenticated_http": http.StatusUnauthorized,
			"normal_mcp_scope_equal": true, "authorized_kbs": len(ids), "database_read_only": true,
			"rpc_path": rpcPath,
		})
		fmt.Println("CONTROLLED_RANK_AB_PREFLIGHT:" + string(preflight))
		if input.SQLTraceOnly {
			counts.reset()
			if !driverCounts.reset() {
				t.Fatal("preflight driver calls have not drained")
			}
		}
		for _, question := range input.Cases {
			started := time.Now()
			tool := "search_knowledge"
			args := map[string]any{
				"query": question.Question, "mode": "hybrid", "limit": input.ResultLimit,
			}
			if input.Comparison == "technical_api_routes" || input.Comparison == "failure_replay" {
				tool, args = question.Tool, question.Arguments
			}
			code, response := rpc(input.Key, "tools/call", map[string]any{
				"name": tool, "arguments": args,
			})
			var payload any = response
			if !json.Valid(response) {
				payload = string(response)
			}
			row := map[string]any{
				"case": question.ID, "candidate": candidate, "http": code, "response": payload,
				"duration_ms":    float64(time.Since(started).Microseconds()) / 1000,
				"authorized_kbs": len(ids), "original_question": input.Comparison == "ranking",
				"scope_narrowed": false,
				"comparison":     input.Comparison, "tool": tool,
				"rpc_path":                            rpcPath,
				"explicit_document_read":              input.Comparison == "technical_api_routes",
				"result_limit":                        input.ResultLimit,
				"read_phase_facts":                    input.ReadPhaseFacts || input.ReadPhaseFactsProductionDefault,
				"read_phase_facts_production_default": input.ReadPhaseFactsProductionDefault,
				"runtime_baseline_sha":                input.RuntimeSHA, "database_read_only": true,
				"transport": "actual Go MCP handler with normal authentication; no listener or worker",
			}
			if input.Comparison == "failure_replay" {
				row["failure"] = observedFailure
				row["frozen_quality_protocol"] = false
				delete(row, "result_limit")
			}
			if input.Comparison == "technical_api_routes" {
				delete(row, "result_limit")
				delete(row, "scope_narrowed")
				row["document_read_limit"] = question.Arguments["limit"]
				row["normal_authorized_scope_unchanged"] = true
			}
			raw, err := json.Marshal(row)
			if err != nil {
				t.Fatal("cannot retain the actual comparison response")
			}
			fmt.Println("CONTROLLED_RANK_AB_ROW:" + string(raw))
		}
		if portal.ClosePortalCandidateWork() != nil {
			t.Fatal("candidate work did not shut down cleanly")
		}
		if input.SQLTraceOnly {
			drainContext, cancelDrain := context.WithTimeout(context.Background(), 3*time.Second)
			drained := driverCounts.waitForDrain(drainContext)
			cancelDrain()
			driverSnapshot := driverCounts.snapshot()
			counts.mu.Lock()
			raw, marshalErr := json.Marshal(map[string]any{
				"case": input.Cases[0].ID, "total_gorm_query_completions": counts.Total,
				"categories": counts.Queries, "errors": counts.Errors,
				"pgx_driver": driverSnapshot,
				"driver_definition": "pgx Query/QueryRow/Exec calls; " +
					"CommandTag confirms server CommandComplete, PgError confirms a server error response; " +
					"other cancellations/errors do not prove wire delivery or execution. " +
					"No SQL, arguments or error text retained; " +
					"driver preparation internals and PostgreSQL internal operations excluded.",
				"transaction_return_definition": "Unpaired pgx commit/rollback starts are closed only " +
					"after the actual stdlib transaction call returns. That return supplies its actual error, " +
					"never an inferred server CommandTag.",
				"scope": "one authenticated Hybrid handler after preflight " +
					"through explicit candidate cancellation and drain",
				"excludes": "preflight, transaction/protocol internals, " +
					"PostgreSQL internal operations, other production processes",
			})
			counts.mu.Unlock()
			if marshalErr != nil {
				t.Fatal("cannot encode SQL trace counts")
			}
			fmt.Println("CONTROLLED_SQL_TRACE_ROW:" + string(raw))
			if !drained || driverSnapshot.InFlight != 0 || driverSnapshot.InvalidEnd != 0 {
				t.Fatal("driver calls did not drain or an end event lacked a matching start")
			}
		}
	}
}

func controlledFailureReplayTool(name string) bool {
	switch name {
	case "search_knowledge", "search_documents", "grep_chunks", "read_document",
		"wiki_search", "wiki_read_page", "list_knowledge_bases", "get_knowledge_base",
		"list_documents", "wiki_index":
		return true
	default:
		return false
	}
}

func TestControlledFailureReplayNeverEnablesWrites(t *testing.T) {
	for _, name := range []string{"search_knowledge", "search_documents", "grep_chunks", "read_document"} {
		if !controlledFailureReplayTool(name) {
			t.Fatal("historical read operation unavailable")
		}
	}
	for _, name := range []string{"create_document", "add_knowledge", "upload_file", "delete_document", ""} {
		if controlledFailureReplayTool(name) {
			t.Fatal("diagnostic protocol enabled a write or unknown operation")
		}
	}
}
