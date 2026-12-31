package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newMeteredWikiBatch(
	t *testing.T, rdb *redis.Client,
) (*wikiIngestService, *gorm.DB, *wikiPageRetryStore, *wikiPageRetryModel, *wikiPageRetryChunks) {
	t.Helper()
	s, db, store, m, ch := newWikiPageRetryBatch(t, rdb)
	require.NoError(t, db.AutoMigrate(&types.TaskDeadLetter{}, &types.WikiIngestResult{},
		&types.WikiPageContribution{},
		&types.WikiIngestMapStep{}, &types.WikiIngestPlan{}, &types.WikiIngestPageProgress{}))
	require.NoError(t, db.Exec("PRAGMA foreign_keys=ON").Error)
	require.NoError(t, db.Exec(housekeepingSpansDDL).Error)
	s.progressRepo = s.pendingRepo.(interfaces.WikiIngestProgressRepository)
	s.deadLetterRepo = apprepo.NewTaskDeadLetterRepository(db)
	return s, db, store, m, ch
}

func TestWikiIngestCostBounds(t *testing.T) {
	for _, mode := range []string{"lite", "redis"} {
		expected := map[string]int{
			"normal": 6, "once": 7, "conflict": 8, "handoff": 6, "table": 7, "long": 5, "checkpoint": 4, "auth": 1,
		}
		for scenario, want := range expected {
			t.Run(mode+"/"+scenario, func(t *testing.T) {
				ctx := context.Background()
				var rdb *redis.Client
				if mode == "redis" {
					rdb = redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
					t.Cleanup(func() { _ = rdb.Close() })
				}
				s, db, store, m, ch := newMeteredWikiBatch(t, rdb)
				task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
				switch scenario {
				case "auth":
					m.respond = func(context.Context, string, string, int) (string, error) {
						return "", fmt.Errorf("status 401 secret-provider-text")
					}
				case "table":
					original := "|Name|Team|\n|---|---|\n|Alice|A|\n|Bob|B|\n|Carol|C|\n|Dan|D|\n|Eve|E|"
					require.NoError(
						t,
						db.Model(&types.WikiPage{}).
							Where("slug = ?", "entity/alpha").
							Update("content", original).
							Error,
					)
				case "long":
					slug := "entity/" + strings.Repeat("a", 129-7)
					m.respond = longWikiSlugResponse(slug)
				case "once", "conflict":
					store.beforeWrite = func(_ context.Context, p *types.WikiPage, call int) error {
						if p.Slug == "entity/alpha" && (call == 1 || scenario == "conflict") {
							return apprepo.ErrWikiPageConflict
						}
						return nil
					}
				case "checkpoint":
					require.NoError(
						t,
						db.Exec(
							"CREATE TRIGGER fail_plan_insert BEFORE INSERT ON wiki_ingest_plans"+
								" BEGIN SELECT RAISE(ABORT, 'injected plan failure'); END",
						).Error,
					)
				case "handoff":
					require.NoError(
						t,
						db.Exec(
							"CREATE TRIGGER fail_finalize BEFORE INSERT ON task_pending_ops WHEN"+
								" NEW.task_type = 'wiki:finalize' BEGIN "+
								"SELECT RAISE(ABORT, 'injected finalize failure'); END",
						).Error,
					)
				}
				var pending int64
				rounds := 0
				for range 12 {
					rounds++
					err := s.ProcessWikiIngest(ctx, task)
					if scenario == "checkpoint" || scenario == "handoff" {
						require.ErrorContains(t, err, "injected")
					} else {
						require.NoError(t, err)
					}
					require.NoError(
						t,
						db.Model(&types.TaskPendingOp{}).Where("task_type=?", wikiTaskType).Count(&pending).Error,
					)
					if pending == 0 {
						break
					}
				}
				require.Zero(t, pending)
				// Fresh deliveries and sweeps must not create new work after termination.
				require.NoError(t, s.ProcessWikiIngest(ctx, task))

				total := 0
				for _, n := range m.calls {
					total += n
				}
				require.Equal(t, want, total)
				var result types.WikiIngestResult
				require.NoError(t, db.First(&result).Error)
				require.EqualValues(t, total, result.ModelCalls)
				require.NotContains(t, result.LastError, "secret-provider-text")
				wantStatus := "completed"
				switch scenario {
				case "conflict", "table", "handoff":
					wantStatus = "partial"
				case "auth", "checkpoint":
					wantStatus = "failed"
				}
				require.Equal(t, wantStatus, result.Status)
				if wantStatus == "completed" {
					require.Nil(t, result.DeadLetterID)
				} else {
					require.NotNil(t, result.DeadLetterID)
				}
				if scenario == "conflict" {
					require.Equal(t, 2, result.PageRetries)
				}
				if scenario == "normal" {
					require.EqualValues(t, 6, result.ReportedCalls)
					require.EqualValues(t, 60, result.Tokens)
				}
				if scenario == "long" || scenario == "auth" {
					require.Zero(t, result.ReportedCalls)
				}
				t.Logf(
					"COMPARE %s %s rounds=%d map=%d calls=%d pending=%d status=%s",
					mode,
					scenario,
					rounds,
					ch.reads.Load(),
					total,
					pending,
					result.Status,
				)
				if scenario == "table" {
					var page types.WikiPage
					require.NoError(t, db.Where("slug=?", "entity/alpha").First(&page).Error)
					require.Contains(t, page.Content, "Alice")
					require.Contains(
						t,
						m.captured("wiki_page_modify:entity/alpha")[1],
						"preserving every existing table row",
					)
				}
				if scenario == "checkpoint" {
					require.NotEmpty(t, result.Checkpoint)
				}
				if scenario == "conflict" || scenario == "handoff" || scenario == "checkpoint" {
					require.NoError(t, db.Exec("DROP TRIGGER IF EXISTS fail_plan_insert").Error)
					store.beforeWrite = nil
					require.NoError(t, db.Exec("DROP TRIGGER IF EXISTS fail_finalize").Error)
					retryCostDocument(t, db, wantStatus)
					require.NoError(t, s.ProcessWikiIngest(ctx, task))
					var resumed types.WikiIngestResult
					require.NoError(t, db.First(&resumed).Error)
					require.Equal(t, "completed", resumed.Status)
					require.Empty(t, resumed.Checkpoint)
					require.Equal(t, resumed.PagesTotal, resumed.PagesDone)
					extra := 0
					if scenario == "checkpoint" {
						extra = 2
					}
					if scenario == "conflict" {
						extra = 1
					}
					require.EqualValues(t, total+extra, resumed.ModelCalls)
					require.EqualValues(t, 1, ch.reads.Load())
					require.Equal(t, 1, store.count("entity/beta"))
				}
			})
		}
	}
}

func retryCostDocument(t *testing.T, db *gorm.DB, status string) {
	t.Helper()
	ctx := context.Background()
	require.NoError(
		t,
		db.Exec(
			"CREATE TABLE chunks (id TEXT PRIMARY KEY,tenant_id"+
				" INTEGER,knowledge_base_id TEXT,knowledge_id TEXT,chunk_type TEXT,"+
				"content TEXT,index_status TEXT,deleted_at DATETIME)",
		).Error,
	)
	require.NoError(t, db.Exec("INSERT INTO chunks VALUES ('c',7,'kb-1','k-1','text','source','ready',NULL)").Error)
	recovery := apprepo.NewWikiRecoveryRepository(db)
	list, err := recovery.ListDocuments(ctx, 7, "kb-1", status, 1, 10)
	require.NoError(t, err)
	require.Len(t, list.Documents, 1)
	require.EqualValues(t, 1, list.FailedTotal)
	require.Equal(t, "completed", list.Documents[0].ParseStatus)
	if status == "partial" {
		require.Positive(t, list.Documents[0].PagesDone)
	}
	require.NotNil(t, list.Documents[0].WikiUpdatedAt)
	for _, want := range []int{1, 0} {
		n, err := recovery.RetryDocuments(ctx, 7, "kb-1", []string{"k-1"})
		require.NoError(t, err)
		require.Equal(t, want, n)
	}
}

func (s *wikiPageRetryStore) ReconcileAppliedPage(
	ctx context.Context,
	tenant uint64,
	kb string,
	receipt types.WikiIngestPageProgress,
) error {
	return s.WikiPageService.(interfaces.WikiPageProgressFinisher).ReconcileAppliedPage(ctx, tenant, kb, receipt)
}

func TestWikiLongFinalizeKeyPostgresMigration(t *testing.T) {
	ctx := context.Background()
	db := wikiIngestProgressDB(t, "postgres")
	require.NoError(
		t,
		db.Exec("ALTER TABLE wiki_pages ALTER COLUMN source_refs TYPE JSONB USING source_refs::jsonb").Error,
	)
	require.NoError(t, db.Exec("CREATE EXTENSION IF NOT EXISTS pg_trgm").Error)
	s := newWikiIngestProgressService(t, db)
	m := newWikiPageRetryModel()
	s.modelService = wikiPageRetryModelService{model: m}
	s.chunkRepo = &wikiPageRetryChunks{}
	enqueueWikiIngestProgressDoc(t, s, db, "k-1")
	slug := "entity/" + strings.Repeat("a", 122)
	m.respond = longWikiSlugResponse(slug)
	require.NoError(t, db.Exec("ALTER TABLE task_pending_ops ALTER COLUMN dedup_key TYPE VARCHAR(128)").Error)
	raw, err := json.Marshal(WikiIngestPayload{TenantID: 7, KnowledgeBaseID: wikiIngestProgressTestKB})
	require.NoError(t, err)
	task := asynq.NewTask(types.TypeWikiIngest, raw)
	require.ErrorContains(t, s.ProcessWikiIngest(ctx, task), "22001")
	before := 0
	for _, n := range m.calls {
		before += n
	}
	var pending types.TaskPendingOp
	require.NoError(t, db.Where("task_type=?", wikiTaskType).First(&pending).Error)
	require.Equal(t, 1, pending.FailCount)
	sql, err := os.ReadFile("../../../migrations/versioned/000141_task_pending_dedup_text.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(sql)).Error)
	pool, e := db.DB()
	require.NoError(t, e)
	pool.SetMaxIdleConns(0)
	pool.SetMaxIdleConns(2)
	require.NoError(t, s.ProcessWikiIngest(ctx, task))
	after := 0
	for _, n := range m.calls {
		after += n
	}
	require.Equal(t, before, after)
	var left, queued int64
	require.NoError(t, db.Model(&types.TaskPendingOp{}).Where("task_type=?", wikiTaskType).Count(&left).Error)
	require.NoError(
		t,
		db.Model(&types.TaskPendingOp{}).
			Where("task_type=? AND dedup_key=?", wikiFinalizeTaskType, slug).
			Count(&queued).
			Error,
	)
	require.Zero(t, left)
	require.EqualValues(t, 1, queued)
	t.Logf(
		"PG_COMBO calls before migration=%d after recovery=%d pending=%d long finalize key rows=%d",
		before,
		after,
		left,
		queued,
	)
}

func TestWikiFinalizeDoesNotRepeatIndex(t *testing.T) {
	ctx := context.Background()
	s, db, _, m, _ := newWikiPageRetryBatch(t, nil)
	require.NoError(
		t,
		db.AutoMigrate(
			&types.TaskDeadLetter{},
			&types.WikiIngestResult{},
			&types.WikiIngestMapStep{}, &types.WikiIngestPlan{},
			&types.WikiIngestPageProgress{},
		),
	)
	s.progressRepo = s.pendingRepo.(interfaces.WikiIngestProgressRepository)
	task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
	_, err := s.wikiService.CreatePage(
		ctx,
		&types.WikiPage{
			TenantID:        7,
			KnowledgeBaseID: "kb-1",
			Slug:            "index",
			Title:           "Index",
			PageType:        types.WikiPageTypeIndex,
			Content:         "A previous introduction.",
		},
	)
	require.NoError(t, err)
	require.NoError(
		t,
		db.Model(&types.WikiPage{}).
			Where("slug=?", "entity/alpha").
			Update("content", "|Name|Team|\n|---|---|\n|Alice|A|\n|Bob|B|\n|Carol|C|\n|Dan|D|\n|Eve|E|").
			Error,
	)
	require.NoError(
		t,
		db.Exec(
			"CREATE TRIGGER fail_trim BEFORE DELETE ON task_pending_ops WHEN"+
				" OLD.task_type='wiki:finalize' BEGIN SELECT RAISE(ABORT,'trim failed'); END",
		).Error,
	)
	require.NoError(t, s.ProcessWikiIngest(ctx, task))
	require.ErrorContains(
		t,
		s.ProcessWikiFinalize(ctx, asynq.NewTask(types.TypeWikiFinalize, task.Payload())),
		"trim failed",
	)
	require.NoError(t, db.Exec("DROP TRIGGER fail_trim").Error)
	for range 6 {
		require.NoError(t, s.ProcessWikiIngest(ctx, task))
		require.NoError(t, s.ProcessWikiFinalize(ctx, asynq.NewTask(types.TypeWikiFinalize, task.Payload())))
	}
	t.Logf("INDEX_PROBE %v", m.calls)
	require.Equal(t, 1, m.count("wiki_index_intro"))
}

func TestWikiHousekeepingCannotResetPlanBudget(t *testing.T) {
	ctx := context.Background()
	s, db, _, m, _ := newWikiPageRetryBatch(t, nil)
	require.NoError(
		t,
		db.AutoMigrate(
			&types.TaskDeadLetter{},
			&types.WikiIngestResult{},
			&types.WikiIngestMapStep{}, &types.WikiIngestPlan{},
			&types.WikiIngestPageProgress{},
		),
	)
	s.progressRepo = s.pendingRepo.(interfaces.WikiIngestProgressRepository)
	task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
	require.NoError(t, db.Exec(housekeepingSpansDDL).Error)
	s.spanTracker = NewSpanTracker(apprepo.NewKnowledgeSpanRepository(db), db)
	stale := time.Now().Add(-72 * time.Hour)
	require.NoError(t, db.Exec("UPDATE knowledges SET updated_at=? WHERE id='k-1'", stale).Error)
	insertTreeSpan(t, db, "k-1", "post", "", types.StagePostProcess, types.SpanKindStage, types.SpanStatusDone, stale)
	h := newHousekeepingSvcForTest(db)
	q := &wikiGuardTaskQueue{}
	h.task = q
	require.NoError(
		t,
		db.Exec(
			"CREATE TRIGGER fail_plan BEFORE INSERT ON wiki_ingest_plans BEGIN"+
				" SELECT RAISE(ABORT, 'injected plan failure'); END",
		).Error,
	)
	for i := 1; i <= 12; i++ {
		err := s.ProcessWikiIngest(ctx, task)
		if i == 1 {
			require.ErrorContains(t, err, "injected plan failure")
		} else {
			require.NoError(t, err)
		}
		h.wikiKicks["kb-1"] = stale
		require.NoError(
			t,
			db.Exec("UPDATE knowledge_processing_spans SET updated_at=datetime(updated_at, '-3 hours')").Error,
		)
		h.runSweep(ctx)
	}
	require.Empty(t, q.tasks)
	require.Equal(t, 1, m.count("wiki_summary"))
}

func TestWikiArchiveFailureCannotRestartModel(t *testing.T) {
	ctx := context.Background()
	s, db, _, m, _ := newMeteredWikiBatch(t, nil)
	task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
	m.respond = func(context.Context, string, string, int) (string, error) { return "", fmt.Errorf("status 401") }
	require.NoError(
		t,
		db.Exec(
			"CREATE TRIGGER fail_archive BEFORE INSERT ON task_dead_letters BEGIN"+
				" SELECT RAISE(ABORT,'archive unavailable'); END",
		).Error,
	)
	require.ErrorContains(t, s.ProcessWikiIngest(ctx, task), "archive unavailable")
	// Recover the model while the first document is still waiting for archival.
	m.respond = nil
	seedWikiLookupTask(t, s, db, "kb-1", "healthy")
	for range 3 {
		require.ErrorContains(t, s.ProcessWikiIngest(ctx, task), "archive unavailable")
	}
	var healthy types.WikiIngestResult
	require.NoError(t, db.Where("knowledge_id=?", "healthy").Take(&healthy).Error)
	require.Equal(t, "completed", healthy.Status)
	require.Equal(t, 1, healthy.Attempts)
	require.NoError(t, db.Exec("DROP TRIGGER fail_archive").Error)
	require.NoError(t, s.ProcessWikiIngest(ctx, task))
	require.Equal(t, 2, m.count("wiki_candidate_slug"))
	var result types.WikiIngestResult
	require.NoError(t, db.Where("knowledge_id=?", "k-1").Take(&result).Error)
	require.EqualValues(t, 1, result.ModelCalls)
	require.Equal(t, "failed", result.Status)
	require.Contains(t, result.LastError, "authorization")
	require.NotNil(t, result.DeadLetterID)
	require.Zero(t, wikiSettlementSlots(t, db, "k-1"))
}

func TestWikiMissingModelCanBeRecovered(t *testing.T) {
	ctx := context.Background()
	s, db, _, _, _ := newWikiPageRetryBatch(t, nil)
	require.NoError(
		t,
		db.AutoMigrate(
			&types.TaskDeadLetter{},
			&types.WikiIngestResult{},
			&types.WikiIngestMapStep{}, &types.WikiIngestPlan{},
			&types.WikiIngestPageProgress{},
		),
	)
	require.NoError(t, db.Exec(housekeepingSpansDDL).Error)
	s.progressRepo = s.pendingRepo.(interfaces.WikiIngestProgressRepository)
	task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
	source := s.modelService
	s.modelService = &wikiUnavailableModelService{err: ErrModelNotFound}
	require.NoError(t, s.ProcessWikiIngest(ctx, task))
	var failed types.WikiIngestResult
	require.NoError(t, db.First(&failed).Error)
	require.Equal(t, "failed", failed.Status)
	require.Contains(t, failed.LastError, "knowledge base workspace")
	retryCostDocument(t, db, "failed")
	s.modelService = source
	require.NoError(t, s.ProcessWikiIngest(ctx, task))
	var result types.WikiIngestResult
	require.NoError(t, db.First(&result).Error)
	require.Equal(t, "completed", result.Status)
	require.EqualValues(t, 6, result.ModelCalls)
}

func longWikiSlugResponse(slug string) func(context.Context, string, string, int) (string, error) {
	return func(_ context.Context, purpose, _ string, _ int) (string, error) {
		switch purpose {
		case "wiki_candidate_slug", "wiki_knowledge_extract":
			return `{"entities":[{"name":"Gamma","slug":"` + slug + `",` +
				`"description":"Gamma project","details":"Gamma facts"}],"concepts":[]}`, nil
		case "wiki_summary":
			return "SUMMARY: Gamma project\n\nThe source describes Gamma.", nil
		case "wiki_chunk_citation":
			return `{"citations":{},"new_slugs":[]}`, nil
		case "wiki_taxonomy_plan":
			return `{"assignments":[]}`, nil
		case "wiki_deduplication":
			return `{"decisions":[]}`, nil
		case "wiki_page_modify":
			return "SUMMARY: Gamma\n\nGamma project details.", nil
		}
		return "", fmt.Errorf("unexpected purpose %s", purpose)
	}
}

func TestWikiPlanFailureDoesNotChargeHealthySibling(t *testing.T) {
	ctx := context.Background()
	s, db, _, _, _ := newMeteredWikiBatch(t, nil)
	task := seedWikiLookupTask(t, s, db, "kb-1", "healthy")
	seedWikiLookupTask(t, s, db, "kb-1", "bad")
	require.NoError(t, db.Exec(`CREATE TRIGGER bad_plan BEFORE INSERT ON wiki_ingest_plans
		WHEN NEW.knowledge_id='bad' BEGIN SELECT RAISE(ABORT,'bad plan'); END`).Error)
	require.ErrorContains(t, s.ProcessWikiIngest(ctx, task), "bad plan")
	var healthy, bad types.WikiIngestResult
	require.NoError(t, db.Where("knowledge_id='healthy'").Take(&healthy).Error)
	require.NoError(t, db.Where("knowledge_id='bad'").Take(&bad).Error)
	require.Equal(t, "completed", healthy.Status)
	require.Equal(t, 1, healthy.Attempts)
	require.Equal(t, 3, healthy.PagesDone)
	require.Equal(t, "failed", bad.Status)
	require.NotEmpty(t, bad.Checkpoint)
	require.Zero(t, wikiSettlementSlots(t, db, "healthy"))
	require.Zero(t, wikiSettlementSlots(t, db, "bad"))
}

func TestWikiUnreadablePlanDoesNotBlockFreshDocument(t *testing.T) {
	ctx := context.Background()
	s, db, _, m, _ := newMeteredWikiBatch(t, nil)
	task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
	require.NoError(t, db.Exec(`CREATE TRIGGER bad_plan BEFORE INSERT ON wiki_ingest_plans
		BEGIN SELECT RAISE(ABORT,'bad plan'); END`).Error)
	require.ErrorContains(t, s.ProcessWikiIngest(ctx, task), "bad plan")
	require.NoError(t, db.Exec("DROP TRIGGER bad_plan").Error)
	retryCostDocument(t, db, "failed")
	require.NoError(t, db.Exec("UPDATE wiki_ingest_plans SET payload=?", []byte(`{"Version":999}`)).Error)
	seedWikiLookupTask(t, s, db, "kb-1", "healthy")
	require.ErrorContains(t, s.ProcessWikiIngest(ctx, task), "unsupported wiki plan version")
	var healthy types.WikiIngestResult
	require.NoError(t, db.Where("knowledge_id='healthy'").Take(&healthy).Error)
	require.Equal(t, "completed", healthy.Status)
	require.Equal(t, 1, healthy.Attempts)
	require.Equal(t, 2, m.count("wiki_candidate_slug"))
}

func TestWikiDisableDuringRecoveryPreservesReceipts(t *testing.T) {
	ctx := context.Background()
	s, db, store, _, chunks := newMeteredWikiBatch(t, nil)
	task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
	store.beforeWrite = func(_ context.Context, p *types.WikiPage, _ int) error {
		if p.Slug == "entity/alpha" {
			return apprepo.ErrWikiPageConflict
		}
		return nil
	}
	require.NoError(t, s.ProcessWikiIngest(ctx, task))
	retryCostDocument(t, db, "partial")
	enabled := false
	s.kbService.(*wikiLookupKBService).kb.WikiConfig.AutoGenerate = &enabled
	// A failed archive must leave the live plan, queue and slot intact.
	require.NoError(t, db.Exec(`CREATE TRIGGER no_archive BEFORE INSERT ON task_dead_letters
		BEGIN SELECT RAISE(ABORT,'archive unavailable'); END`).Error)
	require.ErrorContains(t, s.ProcessWikiIngest(ctx, task), "archive unavailable")
	require.Equal(t, 1, wikiSettlementSlots(t, db, "k-1"))
	require.NoError(t, db.Exec("DROP TRIGGER no_archive").Error)
	require.NoError(t, s.ProcessWikiIngest(ctx, task))
	require.Zero(t, wikiSettlementSlots(t, db, "k-1"))
	recovery := apprepo.NewWikiRecoveryRepository(db)
	list, err := recovery.ListDocuments(ctx, 7, "kb-1", "partial", 1, 20)
	require.NoError(t, err)
	require.Len(t, list.Documents, 1)
	require.Equal(t, 2, list.Documents[0].PagesDone)
	enabled = true
	store.beforeWrite = nil
	n, err := recovery.RetryDocuments(ctx, 7, "kb-1", []string{"k-1"})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.NoError(t, s.ProcessWikiIngest(ctx, task))
	var result types.WikiIngestResult
	require.NoError(t, db.First(&result).Error)
	require.Equal(t, "completed", result.Status)
	require.Equal(t, 3, result.PagesDone)
	require.Equal(t, list.Documents[0].ModelCalls+1, result.ModelCalls)
	require.EqualValues(t, 1, chunks.reads.Load())
	require.Equal(t, 1, store.count("entity/beta"))
	require.Zero(t, wikiSettlementSlots(t, db, "k-1"))
}

func TestWikiAuthStopsNewRequestsOnlyInCurrentBatch(t *testing.T) {
	for _, status := range []string{"HTTP 401 unauthorized", "status code: 403 Forbidden"} {
		t.Run(status, func(t *testing.T) {
			ctx := context.Background()
			s, db, _, m, _ := newMeteredWikiBatch(t, nil)
			task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
			s.kbService.(*wikiLookupKBService).kb.WikiConfig.IngestReduceParallel = 1
			var requests atomic.Int64
			m.respond = func(_ context.Context, purpose, _ string, _ int) (string, error) {
				if purpose == "wiki_page_modify" {
					requests.Add(1)
					return "", fmt.Errorf("provider returned %s", status)
				}
				return wikiCostFixtureResponse(purpose, 20)
			}
			require.NoError(t, s.ProcessWikiIngest(ctx, task))
			require.EqualValues(t, 1, requests.Load())
			var r types.WikiIngestResult
			require.NoError(t, db.First(&r).Error)
			require.Contains(t, r.LastError, "authorization")
			require.Equal(t, 1, r.PagesDone, "the local summary can still be saved")
			retryCostDocument(t, db, r.Status)
			m.respond = nil
			require.NoError(t, s.ProcessWikiIngest(ctx, task))
			var resumed types.WikiIngestResult
			require.NoError(t, db.First(&resumed).Error)
			require.Equal(t, "completed", resumed.Status)
			require.Equal(t, r.ModelCalls+20, resumed.ModelCalls)
		})
	}
	for _, msg := range []string{
		"status 403: qpm limit", "HTTP 403: rate limit", "status 429", "request id 40123", "used 403 tokens",
	} {
		require.False(t, wikiAuthorizationDenied(fmt.Errorf("provider: %s", msg)), msg)
	}
}

func wikiCostFixtureResponse(purpose string, n int) (string, error) {
	switch purpose {
	case "wiki_candidate_slug", "wiki_knowledge_extract":
		var items []string
		for i := 0; i < n; i++ {
			const topic = `{"name":"Topic %d","slug":"entity/topic-%d","description":"facts","details":"more"}`
			items = append(items, fmt.Sprintf(topic, i, i))
		}
		return `{"entities":[` + strings.Join(items, ",") + `],"concepts":[]}`, nil
	case "wiki_summary":
		return "SUMMARY: Topics\n\nA summary of the related topics.", nil
	case "wiki_chunk_citation":
		return `{"citations":{},"new_slugs":[]}`, nil
	case "wiki_taxonomy_plan":
		return `{"assignments":[]}`, nil
	case "wiki_deduplication":
		return `{"decisions":[]}`, nil
	case "wiki_page_modify":
		return "SUMMARY: Topic\n\nA topic that was added.", nil
	default:
		return "", fmt.Errorf("unexpected prompt %q", purpose)
	}
}

func TestWikiPageCountDoesNotMultiplyPlanReads(t *testing.T) {
	var baseline int64
	for _, pages := range []int{2, 20} {
		s, db, _, m, _ := newMeteredWikiBatch(t, nil)
		task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
		var reads atomic.Int64
		queries := db.Callback().Query().After("gorm:query")
		require.NoError(t, queries.Register("count_full_wiki_plans", func(tx *gorm.DB) {
			if plan, ok := tx.Statement.Dest.(*types.WikiIngestPlan); ok && len(plan.Payload) > 0 {
				reads.Add(1)
			}
		}))
		m.respond = func(_ context.Context, purpose, _ string, _ int) (string, error) {
			return wikiCostFixtureResponse(purpose, pages)
		}
		require.NoError(t, s.ProcessWikiIngest(context.Background(), task))
		var result types.WikiIngestResult
		require.NoError(t, db.First(&result).Error)
		require.Equal(t, "completed", result.Status)
		require.Equal(t, pages+1, result.PagesDone)
		if baseline == 0 {
			baseline = reads.Load()
			require.Positive(t, baseline)
		}
		require.LessOrEqual(t, reads.Load(), baseline)
	}
}
