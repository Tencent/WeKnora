package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type checkpointModelMetadata struct {
	interfaces.ModelService
	model *types.Model
}

func (m *checkpointModelMetadata) GetModelByID(context.Context, string) (*types.Model, error) {
	modelCopy := *m.model
	return &modelCopy, nil
}

type checkpointProviderChat struct {
	client   *http.Client
	endpoint string
}

func (c *checkpointProviderChat) GetModelName() string { return "synthetic-checkpoint" }
func (c *checkpointProviderChat) GetModelID() string   { return "checkpoint-model" }

func (c *checkpointProviderChat) ChatStream(
	context.Context,
	[]chat.Message,
	*chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	return nil, fmt.Errorf("unused synthetic stream")
}

func (c *checkpointProviderChat) Chat(
	ctx context.Context,
	messages []chat.Message,
	opts *chat.ChatOptions,
) (*types.ChatResponse, error) {
	if os.Getenv("WIKI_CHECKPOINT_CHILD_CRASH") == "before_http" {
		os.Exit(84)
	}
	raw, err := json.Marshal([]any{messages, opts})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, strings.NewReader(string(raw)))
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("API request failed with status %d", resp.StatusCode)
	}
	if os.Getenv("WIKI_CHECKPOINT_CHILD_CRASH") == "after_http" {
		os.Exit(83)
	}
	var result types.ChatResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func wikiCheckpointFixture(t *testing.T) *fixture.Fixture {
	t.Helper()
	dsn := os.Getenv("WIKI_HISTORY_POSTGRES_DSN")
	if dsn == "" {
		if os.Getenv("REQUIRE_WIKI_CHECKPOINT_POSTGRES") == "1" {
			t.Fatal("synthetic PostgreSQL required")
		}
		t.Skip("synthetic Wiki checkpoint PostgreSQL not configured")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", u.Hostname())
	require.Equal(t, "/physical_call_test", u.Path)
	t.Setenv("KNOWHUB_WIKI_PHYSICAL_CALLS", "1")
	t.Setenv("KNOWHUB_WIKI_PAGE_RECOVERY", "1")
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	return f
}

func checkpointTestComposition(db *gorm.DB, server *httptest.Server) (*wikiIngestService, chat.Chat) {
	model := &types.Model{
		ID:         "checkpoint-model",
		TenantID:   1,
		Name:       "synthetic-checkpoint",
		Source:     types.ModelSourceRemote,
		Type:       types.ModelTypeKnowledgeQA,
		Parameters: types.ModelParameters{BaseURL: server.URL, APIKey: "synthetic-only"},
	}
	pages := &wikiPageService{repo: repository.NewWikiPageRepository(db)}
	metadata := &checkpointModelMetadata{model: model}
	inner := &checkpointProviderChat{
		client:   &http.Client{Transport: physicalcall.Transport{Base: http.DefaultTransport}},
		endpoint: server.URL,
	}
	recording := &usageRecordingChat{
		inner:            inner,
		modelID:          model.ID,
		modelFingerprint: physicalModelFingerprint(model),
		physicalRecorder: repository.NewPhysicalModelRecorder(db),
	}
	guarded := &legacyGuardedChat{
		inner:  recording,
		gate:   repository.NewModelRepository(db).(legacyModelInputGate),
		tenant: 1,
	}
	svc := &wikiIngestService{
		wikiService:  pages,
		knowledgeSvc: &knowledgeService{repo: repository.NewKnowledgeRepository(db)},
		chunkRepo:    repository.NewChunkRepository(db),
		modelService: metadata,
	}
	return svc, guarded
}

// This helper is executed in a separate OS process, with only synthetic local
// endpoints. os.Exit intentionally bypasses all defers and normal worker cleanup.
func TestWikiPageCheckpointProcessChild(t *testing.T) {
	if os.Getenv("WIKI_CHECKPOINT_CHILD") != "1" {
		t.Skip("subprocess helper")
	}
	u, err := url.Parse(os.Getenv("WIKI_CHECKPOINT_CHILD_DSN"))
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", u.Hostname())
	require.Regexp(t, regexp.MustCompile(`^/wiki_pending_[a-f0-9]{32}$`), u.Path)
	endpoint, err := url.Parse(os.Getenv("WIKI_CHECKPOINT_CHILD_PROVIDER"))
	require.NoError(t, err)
	require.Equal(t, "http", endpoint.Scheme)
	require.Equal(t, "127.0.0.1", endpoint.Hostname())
	db, err := gorm.Open(postgres.Open(u.String()), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	if os.Getenv("WIKI_CHECKPOINT_CHILD_CRASH") == "before_page_write" {
		require.NoError(t, db.Callback().Update().Before("gorm:update").Register("synthetic_crash", func(tx *gorm.DB) {
			if tx.Statement.Table == "wiki_pages" {
				os.Exit(81)
			}
		}))
	}
	svc, model := checkpointTestComposition(db, &httptest.Server{URL: endpoint.String()})
	run := func(ctx context.Context) error {
		proved, proofErr := repository.BeginWikiMCPGeneration(
			types.WithExecutionTenant(ctx, 1),
			svc.wikiService.(*wikiPageService).repo,
			"public-two",
		)
		if proofErr != nil {
			return proofErr
		}
		return checkpointReduce(
			repository.WithWikiRecoveryBatch(proved),
			t,
			svc,
			model,
			"concept/checkpoint-process",
		)
	}
	if queue := os.Getenv("WIKI_CHECKPOINT_CHILD_QUEUE"); queue != "" {
		require.True(t, strings.HasPrefix(queue, "wiki-checkpoint-crash-"))
		addr := os.Getenv("WIKI_CHECKPOINT_REDIS_ADDR")
		require.True(t, strings.HasPrefix(addr, "127.0.0.1:"))
		rc := redis.NewClient(&redis.Options{Addr: addr, DB: 14})
		defer func() { _ = rc.Close() }()
		done := make(chan error, 1)
		worker := asynq.NewServer(
			asynq.RedisClientOpt{Addr: addr, DB: 14},
			asynq.Config{
				Concurrency:              1,
				Queues:                   map[string]int{queue: 1},
				ShutdownTimeout:          5 * time.Second,
				DelayedTaskCheckInterval: time.Second,
				RetryDelayFunc:           func(int, error, *asynq.Task) time.Duration { return time.Second },
			},
		)
		require.NoError(t, worker.Start(asynq.HandlerFunc(func(ctx context.Context, _ *asynq.Task) error {
			workErr := withWorkerWikiGenerationLease(ctx, rc, "public-two", run)
			done <- workErr
			return workErr
		})))
		select {
		case err = <-done:
		case <-time.After(135 * time.Second):
			err = fmt.Errorf("synthetic Asynq crashed task did not recover naturally")
		}
		worker.Shutdown()
	} else {
		err = run(fixture.Web("A", 1))
	}
	if os.Getenv("WIKI_CHECKPOINT_CHILD_EXPECT_BUSY") == "1" {
		require.ErrorIs(t, err, repository.ErrWikiCheckpointBusy)
		return
	}
	require.NoError(t, err)
	if os.Getenv("WIKI_CHECKPOINT_CHILD_CRASH") == "after_page_commit" {
		os.Exit(82)
	}
}

func TestWikiPageCheckpointPostgresAsynqProcessRestart(t *testing.T) {
	f := wikiCheckpointFixture(t)
	addr := os.Getenv("WIKI_CHECKPOINT_REDIS_ADDR")
	require.True(t, strings.HasPrefix(addr, "127.0.0.1:"))
	var calls atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		calls.Add(1)
		_, _ = io.WriteString(
			w,
			"{\"content\":\"SUMMARY: Synthetic summary\\n\\ngenerated synthetic response\",\"finish_r"+
				"eason\":\"stop\",\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":3}}",
		)
	}))
	defer provider.Close()
	repo := repository.NewWikiPageRepository(f.DB)
	seed := checkpointSourceContext(t, repo)
	require.NoError(
		t,
		repo.Create(
			seed,
			&types.WikiPage{
				ID:              "checkpoint-process-page",
				TenantID:        1,
				KnowledgeBaseID: "public-two",
				Slug:            "concept/checkpoint-process",
				Title:           "Synthetic page",
				Content:         "seed synthetic page",
				PageType:        types.WikiPageTypeConcept,
				Status:          types.WikiPageStatusPublished,
				SourceRefs:      types.StringArray{"public-two-doc"},
				Version:         1,
			},
		),
	)
	var databaseName string
	require.NoError(t, f.DB.Raw("SELECT current_database()").Scan(&databaseName).Error)
	u, err := url.Parse(os.Getenv("WIKI_HISTORY_POSTGRES_DSN"))
	require.NoError(t, err)
	u.Path = "/" + databaseName
	queue := "wiki-checkpoint-crash-" + uuid.NewString()
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: addr, DB: 14})
	defer func() { _ = client.Close() }()
	job, err := client.Enqueue(
		asynq.NewTask("synthetic:wiki-checkpoint-crash", []byte(`{}`)),
		asynq.Queue(queue),
		asynq.MaxRetry(1),
		asynq.Retention(time.Minute),
	)
	require.NoError(t, err)
	runChild := func(crash string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
		defer cancel()
		cmd := exec.CommandContext(
			ctx,
			os.Args[0],
			"-test.run=^TestWikiPageCheckpointProcessChild$",
			"-test.timeout=145s",
		)
		cmd.Env = append(
			os.Environ(),
			"WIKI_CHECKPOINT_CHILD=1",
			"WIKI_CHECKPOINT_CHILD_DSN="+u.String(),
			"WIKI_CHECKPOINT_CHILD_PROVIDER="+provider.URL,
			"WIKI_CHECKPOINT_CHILD_CRASH="+crash,
			"WIKI_CHECKPOINT_CHILD_QUEUE="+queue,
		)
		output, childErr := cmd.CombinedOutput()
		if cmd.ProcessState != nil {
			t.Logf(
				"actual synthetic Asynq worker PID=%d exit=%d",
				cmd.ProcessState.Pid(),
				cmd.ProcessState.ExitCode(),
			)
		}
		if childErr != nil {
			t.Logf("synthetic Asynq child output: %s", output)
		}
		return childErr
	}
	err = runChild("before_page_write")
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit)
	require.Equal(t, 81, exit.ExitCode())
	require.EqualValues(t, 1, calls.Load())
	var state string
	require.NoError(t, f.DB.Raw("SELECT state FROM wiki_generation_checkpoints").Scan(&state).Error)
	require.Equal(t, "generated", state)
	// No DEL, FlushDB, retry reset, clock manipulation or inspector RunTask:
	// real Asynq recovery and the original one-minute KB lease expire normally.
	require.NoError(t, runChild(""))
	require.EqualValues(t, 1, calls.Load())
	require.NoError(t, f.DB.Raw("SELECT state FROM wiki_generation_checkpoints").Scan(&state).Error)
	require.Equal(t, "persisted", state)
	inspector := asynq.NewInspector(asynq.RedisClientOpt{Addr: addr, DB: 14})
	defer func() { _ = inspector.Close() }()
	info, err := inspector.GetTaskInfo(queue, job.ID)
	require.NoError(t, err)
	require.Equal(t, asynq.TaskStateCompleted, info.State)
	require.Equal(t, 1, info.Retried, "the original crashed task must recover through its real Asynq lease")
}

func TestWikiPageCheckpointPostgresRealProcessRestart(t *testing.T) {
	for _, point := range []struct {
		name  string
		exit  int
		state string
	}{
		{"before_page_write", 81, "generated"},
		{"after_page_commit", 82, "persisted"},
		{"after_http", 83, "generating"},
		{"before_http", 84, "generating"},
	} {
		t.Run(point.name, func(t *testing.T) {
			f := wikiCheckpointFixture(t)
			var calls atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				calls.Add(1)
				_, _ = io.WriteString(
					w,
					"{\"content\":\"SUMMARY: Synthetic summary\\n\\ngenerated synthetic response\",\"finish_r"+
						"eason\":\"stop\",\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":3}}",
				)
			}))
			defer server.Close()
			seedRepo := repository.NewWikiPageRepository(f.DB)
			seedCtx := checkpointSourceContext(t, seedRepo)
			require.NoError(
				t,
				seedRepo.Create(
					seedCtx,
					&types.WikiPage{
						ID:              "checkpoint-process-page",
						TenantID:        1,
						KnowledgeBaseID: "public-two",
						Slug:            "concept/checkpoint-process",
						Title:           "Synthetic page",
						Content:         "seed synthetic page",
						PageType:        types.WikiPageTypeConcept,
						Status:          types.WikiPageStatusPublished,
						SourceRefs:      types.StringArray{"public-two-doc"},
						Version:         1,
					},
				),
			)
			var databaseName string
			require.NoError(t, f.DB.Raw("SELECT current_database()").Scan(&databaseName).Error)
			u, err := url.Parse(os.Getenv("WIKI_HISTORY_POSTGRES_DSN"))
			require.NoError(t, err)
			u.Path = "/" + databaseName
			runChild := func(crash string, busy bool) error {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				cmd := exec.CommandContext(
					ctx,
					os.Args[0],
					"-test.run=^TestWikiPageCheckpointProcessChild$",
					"-test.timeout=25s",
				)
				cmd.Env = append(
					os.Environ(),
					"WIKI_CHECKPOINT_CHILD=1",
					"WIKI_CHECKPOINT_CHILD_DSN="+u.String(),
					"WIKI_CHECKPOINT_CHILD_PROVIDER="+server.URL,
					"WIKI_CHECKPOINT_CHILD_CRASH="+crash,
				)
				if busy {
					cmd.Env = append(cmd.Env, "WIKI_CHECKPOINT_CHILD_EXPECT_BUSY=1")
				}
				output, childErr := cmd.CombinedOutput()
				if childErr != nil {
					t.Logf("synthetic child exit: %v; output: %s", childErr, output)
				}
				return childErr
			}
			err = runChild(point.name, false)
			var exit *exec.ExitError
			require.ErrorAs(t, err, &exit)
			require.Equal(t, point.exit, exit.ExitCode())
			wantCalls := int64(1)
			if point.name == "before_http" {
				wantCalls = 0
			}
			require.Equal(t, wantCalls, calls.Load())
			var state string
			require.NoError(t, f.DB.Raw("SELECT state FROM wiki_generation_checkpoints").Scan(&state).Error)
			require.Equal(t, point.state, state)
			if point.name == "before_http" {
				require.NoError(t, runChild("", true), "live admission must not be stolen")
				// Simulate only this owned fixture's stale timestamp; no queue or
				// lease changes. Reclamation must still prove no paid attempt.
				require.NoError(t, f.DB.Exec(
					"UPDATE wiki_generation_checkpoints SET updated_at=now()-interval '16 minutes'",
				).Error)
				require.NoError(t, runChild("", false))
				require.EqualValues(t, 1, calls.Load())
				require.NoError(t, f.DB.Raw("SELECT state FROM wiki_generation_checkpoints").Scan(&state).Error)
				require.Equal(t, "persisted", state)
				return
			}
			require.NoError(t, runChild("", point.name == "after_http"))
			require.EqualValues(
				t,
				1,
				calls.Load(),
				"process recovery must not silently replay a paid or unknown generation",
			)
			if point.name != "after_http" {
				require.NoError(
					t,
					f.DB.Raw("SELECT state FROM wiki_generation_checkpoints").Scan(&state).Error,
				)
				require.Equal(t, "persisted", state)
			}
		})
	}
}

func checkpointSourceContext(t *testing.T, repo interfaces.WikiPageRepository) context.Context {
	t.Helper()
	ctx, err := repository.BeginWikiMCPGeneration(fixture.Web("A", 1), repo, "public-two")
	require.NoError(t, err)
	return repository.WithWikiRecoveryBatch(ctx)
}

func checkpointUpdate(slug string) SlugUpdate {
	return SlugUpdate{
		Slug:        slug,
		Type:        types.WikiPageTypeConcept,
		KnowledgeID: "public-two-doc",
		SourceRef:   "public-two-doc",
		DocTitle:    "Synthetic source",
		DocSummary:  "Unchanged synthetic source summary",
		Language:    "English",
		OperationID: 17,
		Item: extractedItem{
			Slug:        slug,
			Name:        "Synthetic concept",
			Description: "Source-backed concept",
			Details:     "Synthetic current source facts",
		},
	}
}

func checkpointReduce(
	ctx context.Context,
	t *testing.T,
	svc *wikiIngestService,
	model chat.Chat,
	slug string,
) error {
	t.Helper()
	_, _, _, err := svc.reduceSlugUpdates(
		ctx,
		model,
		"public-two",
		slug,
		[]SlugUpdate{checkpointUpdate(slug)},
		1,
		svc.newWikiBatchContext("public-two", nil),
		nil,
	)
	return err
}

func TestWikiPageCheckpointPostgresPageFailureRecovery(t *testing.T) {
	f := wikiCheckpointFixture(t)
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		id := calls.Add(1)
		w.Header().Set("X-Request-ID", fmt.Sprintf("synthetic-%d", id))
		_, _ = io.WriteString(
			w,
			"{\"content\":\"SUMMARY: Synthetic summary\\n\\ngenerated synthetic response\",\"finish_r"+
				"eason\":\"stop\",\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":3,\"total_tokens"+
				"\":13}}",
		)
	}))
	defer server.Close()
	svc, model := checkpointTestComposition(f.DB, server)
	pages := svc.wikiService.(*wikiPageService)
	ctx := checkpointSourceContext(t, pages.repo)
	slugs := []string{"concept/checkpoint-a", "concept/checkpoint-b", "concept/checkpoint-c"}
	for i, slug := range slugs {
		require.NoError(
			t,
			pages.repo.Create(
				ctx,
				&types.WikiPage{
					ID:              fmt.Sprintf("checkpoint-page-%d", i),
					TenantID:        1,
					KnowledgeBaseID: "public-two",
					Slug:            slug,
					Title:           "Synthetic page",
					Content:         "seed synthetic page",
					PageType:        types.WikiPageTypeConcept,
					Status:          types.WikiPageStatusPublished,
					SourceRefs:      types.StringArray{"public-two-doc"},
					Version:         1,
				},
			),
		)
	}
	require.NoError(
		t,
		f.DB.Exec("CREATE FUNCTION checkpoint_fail_c() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW."+
			"slug='concept/checkpoint-c' AND NEW.content='generated synthetic response' THEN RAISE EX"+
			"CEPTION 'synthetic page persistence failure'; END IF; RETURN NEW; END $$;\n CREATE TRIGG"+
			"ER checkpoint_fail_c BEFORE UPDATE ON wiki_pages FOR EACH ROW EXECUTE FUNCTION checkpoin"+
			"t_fail_c()").Error,
	)
	var wg sync.WaitGroup
	results := make(chan struct {
		slug string
		err  error
	}, 3)
	for _, slug := range slugs {
		wg.Add(1)
		go func(slug string) {
			defer wg.Done()
			results <- struct {
				slug string
				err  error
			}{slug, checkpointReduce(ctx, t, svc, model, slug)}
		}(slug)
	}
	wg.Wait()
	close(results)
	for result := range results {
		if strings.HasSuffix(result.slug, "-c") {
			require.Error(t, result.err)
		} else {
			require.NoError(t, result.err)
		}
	}
	require.EqualValues(t, 3, calls.Load(), "three pages should each issue one physical provider call")
	var pending, persisted int64
	require.NoError(
		t,
		f.DB.Table("wiki_generation_checkpoints").Where("state='persistence_pending'").Count(&pending).Error,
	)
	require.EqualValues(t, 1, pending)
	require.NoError(
		t,
		f.DB.Table("wiki_generation_checkpoints").Where("state='persisted'").Count(&persisted).Error,
	)
	require.EqualValues(t, 2, persisted)
	require.NoError(
		t,
		f.DB.Exec("DROP TRIGGER checkpoint_fail_c ON wiki_pages; DROP FUNCTION checkpoint_fail_c()").Error,
	)
	// Recreate services and their recorder owner, then acquire a fresh source
	// proof. This case tests object recreation; a process-restart case is separate.
	restarted, restartedModel := checkpointTestComposition(f.DB, server)
	restartedCtx := checkpointSourceContext(t, restarted.wikiService.(*wikiPageService).repo)
	for _, slug := range slugs {
		require.NoError(t, checkpointReduce(restartedCtx, t, restarted, restartedModel, slug))
	}
	require.EqualValues(
		t,
		3,
		calls.Load(),
		"A/B must not regenerate and C must persist the saved result without a new HTTP call",
	)
	require.NoError(
		t,
		f.DB.Table("wiki_generation_checkpoints").Where("state='persisted'").Count(&persisted).Error,
	)
	require.EqualValues(t, 3, persisted)
	var observed int64
	require.NoError(
		t,
		f.DB.Table("physical_model_calls").
			Where("persistence_status='persisted' AND metadata->>'generation_id'<>''").
			Count(&observed).
			Error,
	)
	require.EqualValues(t, 3, observed)
	var recovery struct{ ReuseAttempts, RestoredPages, Acknowledged int64 }
	require.NoError(
		t,
		f.DB.Raw("SELECT sum(reuse_attempts) reuse_attempts,count(*) FILTER(WHERE restored) restored_pages"+
			",sum(completed_acknowledgements) acknowledged FROM wiki_generation_checkpoints").Scan(&recovery).Error,
	)
	require.EqualValues(t, 1, recovery.ReuseAttempts, "only C needs cached output restoration")
	require.EqualValues(
		t,
		1,
		recovery.RestoredPages,
		"C's recovery success is committed atomically with its page",
	)
	require.EqualValues(
		t,
		2,
		recovery.Acknowledged,
		"A/B acknowledge already applied contributions without new HTTP calls",
	)
	// A genuine manual write invalidates its old publication proof. Retrying
	// the original generated contribution must leave the human body untouched.
	manual, err := restarted.wikiService.GetPageBySlug(fixture.Web("A", 1), "public-two", slugs[2])
	require.NoError(t, err)
	manual.Content = "human edited content"
	manual.Title = "Human edited title"
	_, err = restarted.wikiService.UpdatePage(
		types.WithWikiEditSource(fixture.Web("A", 1), types.WikiEditSourceUser),
		manual,
	)
	require.NoError(t, err)
	require.Error(t, checkpointReduce(restartedCtx, t, restarted, restartedModel, slugs[2]))
	require.EqualValues(t, 3, calls.Load())
	var kept string
	require.NoError(t, f.DB.Raw("SELECT content FROM wiki_pages WHERE slug=?", slugs[2]).Scan(&kept).Error)
	require.Equal(t, "human edited content", kept)
}

func TestWikiPageCheckpointPostgresChangedInputs(t *testing.T) {
	for _, variant := range []string{
		"source_revision",
		"source_set_changed",
		"other_source_revision",
		"model_config",
		"context_instructions",
		"source_disabled",
		"source_access_revoked",
		"prompt_version_key",
	} {
		t.Run(variant, func(t *testing.T) {
			f := wikiCheckpointFixture(t)
			var calls atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				calls.Add(1)
				_, _ = io.WriteString(
					w,
					"{\"content\":\"SUMMARY: Synthetic summary\\n\\ngenerated synthetic response\",\"finish_r"+
						"eason\":\"stop\",\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":3}}",
				)
			}))
			defer server.Close()
			svc, model := checkpointTestComposition(f.DB, server)
			repo := svc.wikiService.(*wikiPageService).repo
			addOtherSource := func() {
				require.NoError(
					t,
					f.DB.Exec(
						"INSERT INTO knowledges(id,tenant_id,knowledge_base_id,type,title,source,file_name,parse_"+
							"status,enable_status,channel) VALUES('checkpoint-other-source',1,'public-two','file','Sy"+
							"nthetic other source','synthetic-local','other.txt','completed','enabled','web')",
					).Error,
				)
				require.NoError(
					t,
					f.DB.Exec(
						"INSERT INTO chunks(id,tenant_id,knowledge_base_id,knowledge_id,content,chunk_type,conten"+
							"t_revision,is_enabled,chunk_index,start_at,end_at) VALUES('checkpoint-other-chunk',1,'pu"+
							"blic-two','checkpoint-other-source','Synthetic other source text','text',1,true,0,0,100)",
					).Error,
				)
			}
			if variant == "other_source_revision" {
				addOtherSource()
			}
			ctx := checkpointSourceContext(t, repo)
			require.NoError(
				t,
				f.DB.Exec("CREATE FUNCTION checkpoint_refuse_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN "+
					"RAISE EXCEPTION 'synthetic insert failure'; END $$;\nCREATE TRIGGER checkpoint_refuse_in"+
					"sert BEFORE INSERT ON wiki_pages FOR EACH ROW EXECUTE FUNCTION checkpoint_refuse_insert("+
					")").Error,
			)
			require.Error(t, checkpointReduce(ctx, t, svc, model, "concept/checkpoint-input"))
			require.EqualValues(t, 1, calls.Load())
			var pending int64
			require.NoError(
				t,
				f.DB.Table("wiki_generation_checkpoints").Where("state='persistence_pending'").Count(&pending).Error,
			)
			require.EqualValues(t, 1, pending)
			require.NoError(
				t,
				f.DB.Exec("DROP TRIGGER checkpoint_refuse_insert ON wiki_pages; DROP FUNCTION checkpoint_refuse_ins"+
					"ert()").Error,
			)
			config := &types.WikiConfig{}
			switch variant {
			case "source_set_changed":
				addOtherSource()
			case "other_source_revision":
				require.NoError(
					t,
					f.DB.Exec(
						"UPDATE chunks SET content='Changed other source',content_revision=content_revision+1 WHE"+
							"RE knowledge_id='checkpoint-other-source'",
					).Error,
				)
			case "prompt_version_key":
				var row struct {
					CheckpointKey     string
					InputFingerprints json.RawMessage
				}
				require.NoError(
					t,
					f.DB.Table("wiki_generation_checkpoints").
						Select("checkpoint_key,input_fingerprints").
						Take(&row).
						Error,
				)
				var input repository.WikiCheckpointInput
				require.NoError(t, json.Unmarshal(row.InputFingerprints, &input))
				input.PromptVersion = physicalDigest("synthetic-new-prompt-version")
				handle, cached, err := repository.BeginWikiCheckpoint(
					repository.WithWikiRecoverySession(repository.WithWikiRecoveryBatch(ctx)),
					repo,
					input,
				)
				require.NoError(t, err)
				require.Nil(t, cached, "a changed prompt version cannot reuse the previous output")
				require.NotEqual(t, row.CheckpointKey, repository.WikiCheckpointKey(handle))
				require.EqualValues(
					t,
					1,
					calls.Load(),
					"this case qualifies key invalidation, not a new provider generation",
				)
				return
			case "source_revision":
				changed := f.DB.Exec(
					"UPDATE chunks SET content='changed synthetic source',content_revision=content_revision+1" +
						" WHERE knowledge_id='public-two-doc'",
				)
				require.NoError(t, changed.Error)
				require.Positive(t, changed.RowsAffected)
			case "model_config":
				metadata := svc.modelService.(*checkpointModelMetadata)
				metadata.model.Name = "synthetic-checkpoint-v2"
				// A stale already constructed client must stop before dispatch.
				require.Error(t, checkpointReduce(ctx, t, svc, model, "concept/checkpoint-input"))
				require.EqualValues(t, 1, calls.Load())
				model.(*legacyGuardedChat).inner.(*usageRecordingChat).modelFingerprint = physicalModelFingerprint(
					metadata.model,
				)
			case "context_instructions":
				config.ContentInstructions = "Use the new synthetic format."
			case "source_disabled", "source_access_revoked":
				if variant == "source_disabled" {
					require.NoError(
						t,
						f.DB.Exec("UPDATE knowledges SET enable_status='disabled' WHERE id='public-two-doc'").Error,
					)
				} else {
					require.NoError(
						t,
						f.DB.Create(&types.DataSource{
							ID:                "synthetic-revoked-source",
							TenantID:          1,
							KnowledgeBaseID:   "public-two",
							Name:              "synthetic revoked source",
							Type:              types.ConnectorTypeFeishu,
							Config:            types.JSON(`{}`),
							LegacyAccessState: "revoked",
							Status:            types.DataSourceStatusActive,
						}).Error,
					)
				}
				// Even the retained old proof cannot authorize cached publication.
				require.Error(t, checkpointReduce(ctx, t, svc, model, "concept/checkpoint-input"))
				require.EqualValues(t, 1, calls.Load())
				var pages int64
				require.NoError(t, f.DB.Table("wiki_pages").Count(&pages).Error)
				require.Zero(t, pages)
				return
			}
			fresh := checkpointSourceContext(t, repo)
			_, _, _, err := svc.reduceSlugUpdates(
				fresh,
				model,
				"public-two",
				"concept/checkpoint-input",
				[]SlugUpdate{checkpointUpdate("concept/checkpoint-input")},
				1,
				svc.newWikiBatchContext("public-two", config),
				nil,
			)
			require.NoError(t, err)
			require.EqualValues(
				t,
				2,
				calls.Load(),
				"changed inputs require a new generation rather than stale output reuse",
			)
		})
	}
}

func TestWikiPageCheckpointPostgresAsynqDuplicates(t *testing.T) {
	f := wikiCheckpointFixture(t)
	addr := os.Getenv("WIKI_CHECKPOINT_REDIS_ADDR")
	if addr == "" {
		if os.Getenv("REQUIRE_WIKI_CHECKPOINT_POSTGRES") == "1" {
			t.Fatal("real local Redis required for Asynq checkpoint test")
		}
		t.Skip("real local Redis not configured")
	}
	require.True(t, strings.HasPrefix(addr, "127.0.0.1:"))
	redisClient := redis.NewClient(&redis.Options{Addr: addr, DB: 14})
	defer func() { _ = redisClient.Close() }()
	require.NoError(t, redisClient.Ping(context.Background()).Err())
	queue := "wiki-checkpoint-" + uuid.NewString()
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: addr, DB: 14})
	defer func() { _ = client.Close() }()
	var calls atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		calls.Add(1)
		_, _ = io.WriteString(
			w,
			"{\"content\":\"SUMMARY: Synthetic summary\\n\\ngenerated synthetic response\",\"finish_r"+
				"eason\":\"stop\",\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":3}}",
		)
	}))
	defer provider.Close()
	done := make(chan error, 2)
	worker := asynq.NewServer(
		asynq.RedisClientOpt{Addr: addr, DB: 14},
		asynq.Config{
			Concurrency:              2,
			Queues:                   map[string]int{queue: 1},
			ShutdownTimeout:          5 * time.Second,
			DelayedTaskCheckInterval: time.Second,
			RetryDelayFunc:           func(int, error, *asynq.Task) time.Duration { return time.Second },
		},
	)
	handler := asynq.HandlerFunc(func(ctx context.Context, _ *asynq.Task) error {
		// This is the real generation lease used by production workers; each
		// delivery obtains its own live source proof after acquiring ownership.
		err := withWorkerWikiGenerationLease(ctx, redisClient, "public-two", func(locked context.Context) error {
			svc, model := checkpointTestComposition(f.DB, provider)
			proved, err := repository.BeginWikiMCPGeneration(
				types.WithExecutionTenant(locked, 1),
				svc.wikiService.(*wikiPageService).repo,
				"public-two",
			)
			if err != nil {
				return err
			}
			return checkpointReduce(
				repository.WithWikiRecoveryBatch(proved),
				t,
				svc,
				model,
				"concept/checkpoint-queue",
			)
		})
		if !errors.Is(err, ErrWikiIngestConcurrent) {
			done <- err
		}
		return err
	})
	require.NoError(t, worker.Start(handler))
	defer worker.Shutdown()
	for range 2 {
		_, err := client.Enqueue(
			asynq.NewTask("synthetic:wiki-checkpoint", []byte(`{}`)),
			asynq.Queue(queue),
			asynq.MaxRetry(2),
		)
		require.NoError(t, err)
	}
	for range 2 {
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(20 * time.Second):
			t.Fatal("real Asynq deliveries did not finish")
		}
	}
	require.EqualValues(
		t,
		1,
		calls.Load(),
		"separate real Asynq deliveries must reuse the committed contribution",
	)
}

func TestWikiPageCheckpointPostgresBlockedDependencies(t *testing.T) {
	f := wikiCheckpointFixture(t)
	t.Setenv("KNOWHUB_WIKI_BLOCK_DEPENDENCY_RECOVERY", "1")
	ctx := fixture.Web("A", 1)
	repo := repository.NewWikiPageRepository(f.DB)
	for _, kind := range []string{types.TypeWikiIngest, types.TypeWikiFinalize} {
		require.NoError(
			t,
			f.DB.Create(
				&types.TaskPendingOp{
					TenantID: 1,
					Scope:    types.TaskScopeKnowledgeBase,
					ScopeID:  "public-two",
					TaskType: kind,
					Op:       "ingest",
					DedupKey: "synthetic-block-" + kind,
					Payload:  json.RawMessage(`{"op":"ingest","knowledge_id":"public-two-doc","language":"English"}`),
				},
			).Error,
		)
	}
	require.NoError(
		t,
		repository.WriteWikiProcessingBlock(
			ctx,
			repo,
			1,
			"public-two",
			"source_verification_required",
		),
	)
	expire := func() {
		block, err := repository.ReadWikiProcessingBlock(ctx, repo, "public-two")
		require.NoError(t, err)
		block.RetryAfter = time.Now().Add(-24 * time.Hour)
		raw, err := json.Marshal(block)
		require.NoError(t, err)
		require.NoError(
			t,
			f.DB.Model(&types.TaskPendingOp{}).
				Where("scope='wiki_processing_state' AND scope_id='public-two'").
				Update("payload", raw).
				Error,
		)
	}
	expire()
	queue := &dispatchQueue{}
	for range 20 {
		NewHousekeepingService(f.DB, nil, nil, queue).rearmExpiredWikiBlocks(ctx)
	}
	require.Empty(
		t,
		queue.snapshot(),
		"unchanged blocks must not wake even after repeated housekeeping restarts",
	)
	before, err := repository.WikiBlockDependencyFingerprint(ctx, f.DB, 1, "public-two")
	require.NoError(t, err)
	require.NoError(t, f.DB.Exec("UPDATE knowledges SET updated_at=now() WHERE id='public-two-doc'").Error)
	after, err := repository.WikiBlockDependencyFingerprint(ctx, f.DB, 1, "public-two")
	require.NoError(t, err)
	require.Equal(t, before, after, "time-only updates are not a material source change")
	svc := &wikiIngestService{wikiService: &wikiPageService{repo: repo}}
	require.ErrorIs(t, svc.wikiBlocked(ctx, "public-two"), asynq.SkipRetry)
	require.NoError(
		t,
		f.DB.Exec("UPDATE chunks SET content='materially changed source',content_revision=content_revision+"+
			"1 WHERE knowledge_id='public-two-doc'").Error,
	)
	NewHousekeepingService(f.DB, nil, nil, queue).rearmExpiredWikiBlocks(ctx)
	require.Len(t, queue.snapshot(), 2, "one source change wakes each retained lane")
	for range 20 {
		NewHousekeepingService(f.DB, nil, nil, queue).rearmExpiredWikiBlocks(ctx)
	}
	require.Len(t, queue.snapshot(), 2, "the same changed dependency must not create repeated wakeups")
	require.NoError(
		t,
		svc.wikiBlocked(ctx, "public-two"),
		"a wake marker must not suppress the consumer's fresh validation",
	)
	require.NoError(
		t,
		repository.WriteWikiProcessingBlock(
			ctx,
			repo,
			1,
			"public-two",
			"source_verification_required",
		),
	)
	expire()
	NewHousekeepingService(f.DB, nil, nil, queue).rearmExpiredWikiBlocks(ctx)
	require.Len(t, queue.snapshot(), 2, "a newly refused unchanged state returns to waiting")
	var work int64
	require.NoError(
		t,
		f.DB.Table("task_pending_ops").
			Where("scope=? AND scope_id='public-two'", types.TaskScopeKnowledgeBase).
			Count(&work).
			Error,
	)
	require.EqualValues(t, 2, work, "original business operations are retained")
}

func TestWikiPageCheckpointPostgresConcurrentPageOwners(t *testing.T) {
	f := wikiCheckpointFixture(t)
	var calls atomic.Int64
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if calls.Add(1) == 1 {
			close(entered)
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(
			w,
			"{\"content\":\"SUMMARY: Synthetic summary\\n\\ngenerated synthetic response\",\"finish_r"+
				"eason\":\"stop\",\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":3}}",
		)
	}))
	defer provider.Close()
	defer unblock()
	first, firstModel := checkpointTestComposition(f.DB, provider)
	second, secondModel := checkpointTestComposition(f.DB, provider)
	firstCtx := checkpointSourceContext(t, first.wikiService.(*wikiPageService).repo)
	secondCtx := checkpointSourceContext(t, second.wikiService.(*wikiPageService).repo)
	done := make(chan error, 1)
	go func() { done <- checkpointReduce(firstCtx, t, first, firstModel, "concept/checkpoint-concurrent") }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("first owner did not reach synthetic provider")
	}
	require.ErrorIs(
		t,
		checkpointReduce(secondCtx, t, second, secondModel, "concept/checkpoint-concurrent"),
		repository.ErrWikiCheckpointBusy,
	)
	require.EqualValues(t, 1, calls.Load())
	unblock()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("first owner did not commit")
	}
	fresh := checkpointSourceContext(t, second.wikiService.(*wikiPageService).repo)
	require.NoError(t, checkpointReduce(fresh, t, second, secondModel, "concept/checkpoint-concurrent"))
	require.EqualValues(
		t,
		1,
		calls.Load(),
		"the losing concurrent owner must acknowledge the winner's committed contribution",
	)
}

func TestWikiPageCheckpointPostgresRealModelFactoryTransport(t *testing.T) {
	f := wikiCheckpointFixture(t)
	// Only this serial test process permits its synthetic loopback Provider.
	// The production SSRF wrapper and shared transport are left in the route.
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	var calls atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer synthetic-only" {
			http.Error(w, "invalid synthetic request", http.StatusBadRequest)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-ID", "synthetic-real-factory")
		_, _ = io.WriteString(
			w,
			"{\"id\":\"synthetic-completion\",\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"m"+
				"essage\":{\"role\":\"assistant\",\"content\":\"SUMMARY: Synthetic summary\\n\\ngenerated"+
				" synthetic response\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"co"+
				"mpletion_tokens\":3,\"total_tokens\":13}}",
		)
	}))
	defer provider.Close()
	repo := repository.NewWikiPageRepository(f.DB)
	ctx := checkpointSourceContext(t, repo)
	models := repository.NewModelRepository(f.DB)
	modelRow := &types.Model{
		ID:       "factory-checkpoint-model",
		TenantID: 1,
		Name:     "gpt-4o-mini",
		Source:   types.ModelSourceRemote,
		Type:     types.ModelTypeKnowledgeQA,
		Status:   types.ModelStatusActive,
		Parameters: types.ModelParameters{
			Provider: "openai",
			BaseURL:  provider.URL + "/v1",
			APIKey:   "synthetic-only",
		},
	}
	require.NoError(t, models.Create(ctx, modelRow))
	modelService := NewModelService(models, repository.NewKnowledgeBaseRepository(f.DB), nil, nil, nil, nil)
	AttachPhysicalModelRecorder(modelService, repository.NewPhysicalModelRecorder(f.DB))
	model, err := modelService.GetChatModel(ctx, modelRow.ID)
	require.NoError(t, err)
	svc := &wikiIngestService{
		wikiService:  &wikiPageService{repo: repo},
		knowledgeSvc: &knowledgeService{repo: repository.NewKnowledgeRepository(f.DB)},
		chunkRepo:    repository.NewChunkRepository(f.DB),
		modelService: modelService,
	}
	require.NoError(
		t,
		f.DB.Exec("CREATE FUNCTION checkpoint_factory_refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN"+
			" RAISE EXCEPTION 'synthetic factory persistence failure'; END $$;\nCREATE TRIGGER checkp"+
			"oint_factory_refuse BEFORE INSERT ON wiki_pages FOR EACH ROW EXECUTE FUNCTION checkpoint"+
			"_factory_refuse()").Error,
	)
	require.Error(t, checkpointReduce(ctx, t, svc, model, "concept/checkpoint-factory"))
	require.EqualValues(t, 1, calls.Load())
	require.NoError(
		t,
		f.DB.Exec("DROP TRIGGER checkpoint_factory_refuse ON wiki_pages; DROP FUNCTION checkpoint_factory_r"+
			"efuse()").Error,
	)
	fresh := checkpointSourceContext(t, repo)
	require.NoError(t, checkpointReduce(fresh, t, svc, model, "concept/checkpoint-factory"))
	require.EqualValues(t, 1, calls.Load())
	var observed int64
	require.NoError(
		t,
		f.DB.Table("physical_model_calls").
			Where("provider_request_id='synthetic-real-factory' AND persistence_status='persisted' AND inpu"+
				"t_tokens=10 AND output_tokens=3").
			Count(&observed).
			Error,
	)
	require.EqualValues(
		t,
		1,
		observed,
		"the real DB model service, factory, shared SSRF/safety/HTTP route and page recovery must"+
			" share one physical receipt",
	)
}

func TestWikiPageCheckpointPostgresGuardedPostprocess(t *testing.T) {
	f := wikiCheckpointFixture(t)
	var calls atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		calls.Add(1)
		_, _ = io.WriteString(
			w,
			"{\"content\":\"SUMMARY: Synthetic summary\\n\\ngenerated synthetic response\",\"finish_r"+
				"eason\":\"stop\",\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":3}}",
		)
	}))
	defer provider.Close()
	svc, model := checkpointTestComposition(f.DB, provider)
	pages := svc.wikiService.(*wikiPageService)
	ctx := checkpointSourceContext(t, pages.repo)
	require.NoError(
		t,
		pages.repo.Create(
			ctx,
			&types.WikiPage{
				ID:              "synthetic-linked-page",
				TenantID:        1,
				KnowledgeBaseID: "public-two",
				Slug:            "concept/linked",
				Title:           "Linked title",
				Content:         "Current source-backed linked page",
				PageType:        types.WikiPageTypeConcept,
				Status:          types.WikiPageStatusPublished,
				SourceRefs:      types.StringArray{"public-two-doc"},
				Version:         1,
			},
		),
	)
	require.NoError(t, checkpointReduce(ctx, t, svc, model, "concept/checkpoint-postprocess"))
	page, err := pages.GetPageBySlug(ctx, "public-two", "concept/checkpoint-postprocess")
	require.NoError(t, err)
	page.Content += "\n\n[[concept/linked]]"
	require.NoError(t, pages.UpdateAutoLinkedContent(repository.WithWikiRecoveryPostprocess(ctx), page))
	fresh := checkpointSourceContext(t, pages.repo)
	require.NoError(t, checkpointReduce(fresh, t, svc, model, "concept/checkpoint-postprocess"))
	require.EqualValues(
		t,
		1,
		calls.Load(),
		"guarded postprocessing must not turn an already applied contribution into a new model re"+
			"quest",
	)
	kept, err := pages.GetPageBySlug(fresh, "public-two", "concept/checkpoint-postprocess")
	require.NoError(t, err)
	require.Contains(t, kept.Content, "[[concept/linked]]")
}

func TestWikiPageCheckpointPostgresFaultCallComparison(t *testing.T) {
	f := wikiCheckpointFixture(t)
	var calls atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		calls.Add(1)
		_, _ = io.WriteString(
			w,
			"{\"content\":\"SUMMARY: Synthetic summary\\n\\ngenerated synthetic response\",\"finish_r"+
				"eason\":\"stop\",\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":3}}",
		)
	}))
	defer provider.Close()
	var originalRevision, originalContent string
	for _, phase := range []struct {
		name, flag string
		want       int64
	}{{"original_page_path", "0", 6}, {"durable_page_recovery", "1", 3}} {
		t.Run(phase.name, func(t *testing.T) {
			t.Setenv("KNOWHUB_WIKI_PAGE_RECOVERY", phase.flag)
			// The historical baseline predates BOTH recovery and physical replay
			// admission. Provider HTTP counts remain measured by the same server.
			t.Setenv("KNOWHUB_WIKI_PHYSICAL_CALLS", phase.flag)
			// Restore only this owned synthetic fixture's page state. Sources,
			// model, HTTP endpoint, identities and source revisions stay identical.
			require.NoError(t, f.DB.Exec("DELETE FROM wiki_page_revisions; DELETE FROM wiki_pages").Error)
			svc, model := checkpointTestComposition(f.DB, provider)
			repo := svc.wikiService.(*wikiPageService).repo
			ctx := checkpointSourceContext(t, repo)
			revision, content, ok := repository.WikiPhysicalSourceFingerprints(ctx, nil)
			require.True(t, ok)
			if originalRevision == "" {
				originalRevision, originalContent = revision, content
			} else {
				require.Equal(t, originalRevision, revision)
				require.Equal(t, originalContent, content)
			}
			slugs := []string{"concept/compare-a", "concept/compare-b", "concept/compare-c"}
			for i, slug := range slugs {
				require.NoError(
					t,
					repo.Create(
						ctx,
						&types.WikiPage{
							ID:              fmt.Sprintf("compare-page-%d", i),
							TenantID:        1,
							KnowledgeBaseID: "public-two",
							Slug:            slug,
							Title:           "Synthetic page",
							Content:         "seed synthetic page",
							PageType:        types.WikiPageTypeConcept,
							Status:          types.WikiPageStatusPublished,
							SourceRefs:      types.StringArray{"public-two-doc"},
							Version:         1,
						},
					),
				)
			}
			require.NoError(
				t,
				f.DB.Exec("CREATE FUNCTION checkpoint_compare_refuse() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN"+
					" IF NEW.slug='concept/compare-c' THEN RAISE EXCEPTION 'synthetic compare failure'; END I"+
					"F; RETURN NEW; END $$;\nCREATE TRIGGER checkpoint_compare_refuse BEFORE UPDATE ON wiki_p"+
					"ages FOR EACH ROW EXECUTE FUNCTION checkpoint_compare_refuse()").Error,
			)
			start := calls.Load()
			for _, slug := range slugs {
				err := checkpointReduce(ctx, t, svc, model, slug)
				if strings.HasSuffix(slug, "-c") {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}
			}
			require.NoError(
				t,
				f.DB.Exec("DROP TRIGGER checkpoint_compare_refuse ON wiki_pages; DROP FUNCTION checkpoint_compare_r"+
					"efuse()").Error,
			)
			fresh := checkpointSourceContext(t, repo)
			for _, slug := range slugs {
				require.NoError(t, checkpointReduce(fresh, t, svc, model, slug))
			}
			require.EqualValues(t, phase.want, calls.Load()-start)
			t.Logf("synthetic controlled comparison: %s physical HTTP calls=%d provider-declared synthetic t"+
				"okens=%d; this is not production billing", phase.name, calls.Load()-start, 13*(calls.Load()-start))
		})
	}
}

type checkpointLaneQueue struct {
	dispatchQueue
	refused string
}

func (q *checkpointLaneQueue) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	if task.Type() == q.refused {
		return nil, fmt.Errorf("synthetic lane unavailable")
	}
	return q.dispatchQueue.Enqueue(task, opts...)
}

func TestWikiPageCheckpointPostgresLegacyBlockUpgrade(t *testing.T) {
	for _, variant := range []string{"ready_sources", "invalid_sources", "one_lane_queue_failure"} {
		t.Run(variant, func(t *testing.T) {
			f := wikiCheckpointFixture(t)
			ctx := fixture.Web("A", 1)
			repo := repository.NewWikiPageRepository(f.DB)
			for _, kind := range []string{types.TypeWikiIngest, types.TypeWikiFinalize} {
				require.NoError(
					t,
					f.DB.Create(
						&types.TaskPendingOp{
							TenantID: 1,
							Scope:    types.TaskScopeKnowledgeBase,
							ScopeID:  "public-two",
							TaskType: kind,
							Op:       "ingest",
							DedupKey: "synthetic-legacy-" + kind,
							Payload:  json.RawMessage(`{"op":"ingest","knowledge_id":"public-two-doc"}`),
						},
					).Error,
				)
			}
			t.Setenv("KNOWHUB_WIKI_BLOCK_DEPENDENCY_RECOVERY", "0")
			require.NoError(
				t,
				repository.WriteWikiProcessingBlock(
					ctx,
					repo,
					1,
					"public-two",
					"source_verification_required",
				),
			)
			block, err := repository.ReadWikiProcessingBlock(ctx, repo, "public-two")
			require.NoError(t, err)
			checkedAt := block.CheckedAt
			block.RetryAfter = time.Now().Add(-time.Hour)
			raw, err := json.Marshal(block)
			require.NoError(t, err)
			require.NoError(
				t,
				f.DB.Model(&types.TaskPendingOp{}).
					Where("scope='wiki_processing_state' AND scope_id='public-two'").
					Update("payload", raw).
					Error,
			)
			if variant == "invalid_sources" {
				require.NoError(
					t,
					f.DB.Exec("UPDATE knowledges SET enable_status='disabled' WHERE id='public-two-doc'").Error,
				)
			}
			t.Setenv("KNOWHUB_WIKI_BLOCK_DEPENDENCY_RECOVERY", "1")
			queue := &checkpointLaneQueue{}
			if variant == "one_lane_queue_failure" {
				queue.refused = types.TypeWikiIngest
			}
			NewHousekeepingService(f.DB, nil, nil, queue).rearmExpiredWikiBlocks(ctx)
			switch variant {
			case "invalid_sources":
				require.Empty(t, queue.snapshot())
				parked, err := repository.ReadWikiProcessingBlock(ctx, repo, "public-two")
				require.NoError(t, err)
				require.Len(t, parked.DependencyFingerprint, 64)
				require.True(
					t,
					checkedAt.Equal(parked.CheckedAt),
					"baseline recording must preserve the original refusal time",
				)
				require.NoError(
					t,
					f.DB.Exec("UPDATE knowledges SET enable_status='enabled' WHERE id='public-two-doc'").Error,
				)
			case "one_lane_queue_failure":
				require.Len(t, queue.snapshot(), 1)
				queue.refused = ""
			}
			for range 3 {
				NewHousekeepingService(f.DB, nil, nil, queue).rearmExpiredWikiBlocks(ctx)
			}
			require.Len(
				t,
				queue.snapshot(),
				2,
				"ready work gets one wake per lane; unchanged state must not manufacture another trigger",
			)
			svc := &wikiIngestService{wikiService: &wikiPageService{repo: repo}}
			require.NoError(
				t,
				svc.wikiBlocked(ctx, "public-two"),
				"a recovered legacy block must reach the original consumer validation",
			)
			var calls int64
			require.NoError(t, f.DB.Table("physical_model_calls").Count(&calls).Error)
			require.Zero(t, calls, "read-only readiness hints must never call a provider")
		})
	}
}
