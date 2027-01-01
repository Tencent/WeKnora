package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/middleware/asynqdl"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"go.uber.org/dig"
)

type AsynqTaskParams struct {
	dig.In
	SigningKey AsynqSigningKey

	// Dedicated servers provide minimum capacity for parse, post-process,
	// enrichment, maintenance, and Wiki work. SharedServer is the elastic tier:
	// it also subscribes to core/enrichment queues so either stage can borrow
	// otherwise-idle capacity without consuming the other stage's guarantee.
	CoreServer           *asynq.Server `name:"coreAsynqServer"`
	PostProcessServer    *asynq.Server `name:"postProcessAsynqServer"`
	EnrichmentServer     *asynq.Server `name:"enrichmentAsynqServer"`
	MaintenanceServer    *asynq.Server `name:"maintenanceAsynqServer"`
	SharedServer         *asynq.Server `name:"sharedAsynqServer"`
	WikiServer           *asynq.Server `name:"wikiAsynqServer"`
	KnowledgeService     interfaces.KnowledgeService
	KnowledgeBaseService interfaces.KnowledgeBaseService
	TagService           interfaces.KnowledgeTagService
	DataSourceService    interfaces.DataSourceService
	ChunkExtractor       interfaces.TaskHandler `name:"chunkExtractor"`
	DataTableSummary     interfaces.TaskHandler `name:"dataTableSummary"`
	ImageMultimodal      interfaces.TaskHandler `name:"imageMultimodal"`
	KnowledgePostProcess interfaces.TaskHandler `name:"knowledgePostProcess"`
	KnowledgeAutoTag     interfaces.TaskHandler `name:"knowledgeAutoTag"`
	KnowledgeBaseProfile interfaces.TaskHandler `name:"knowledgeBaseProfile"`
	WikiIngest           interfaces.TaskHandler `name:"wikiIngest"`
	TemporaryDocument    interfaces.TemporaryDocumentService
	MemoryService        interfaces.MemoryService
	DeadLetterRepo       interfaces.TaskDeadLetterRepository
	SpanTracker          service.SpanTracker
	ResourceCleaner      interfaces.ResourceCleaner `optional:"true"`
	Controller           *AsynqController           `optional:"true"`
}

// AsynqController coordinates non-blocking dequeue stop (called immediately on
// SIGTERM so workers stop claiming new Redis tasks during HTTP drain) with
// parallel graceful Shutdown during ResourceCleaner execution.
type AsynqController struct {
	mu      sync.Mutex
	pools   []namedAsynqServer
	stopped bool
}

// NewAsynqController returns an empty controller ready to bind started pools.
func NewAsynqController() *AsynqController {
	return &AsynqController{}
}

func (c *AsynqController) setPools(pools []namedAsynqServer) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.pools = append([]namedAsynqServer(nil), pools...)
	c.mu.Unlock()
}

// Stop signals every started Asynq pool in parallel to stop pulling new tasks
// from Redis while allowing currently active tasks to finish during the HTTP
// drain window. Safe to call when no pools were started (e.g. Lite mode) or
// multiple times.
func (c *AsynqController) Stop() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	c.stopped = true
	pools := append([]namedAsynqServer(nil), c.pools...)
	c.mu.Unlock()

	var wg sync.WaitGroup
	for _, p := range pools {
		if p.srv == nil {
			continue
		}
		wg.Add(1)
		go func(srv *asynq.Server) {
			defer wg.Done()
			srv.Stop()
		}(p.srv)
	}
	wg.Wait()
}

// defaultRedisOpTimeout is the previous hard-coded read timeout. The 100ms
// floor was tight enough to cause spurious i/o timeout errors during bursty
// workloads (large batch uploads, multimodal counter DECRs under load), so we
// raise the default to 500ms while still allowing operators to tune via env.
const defaultRedisOpTimeoutMs = 500

// readRedisOpTimeoutMs reads WEKNORA_REDIS_OP_TIMEOUT_MS, falling back to
// defaultRedisOpTimeoutMs on missing/invalid input. Kept as a separate helper
// so both ReadTimeout and WriteTimeout share the same source of truth.
func readRedisOpTimeoutMs() int {
	if v := strings.TrimSpace(os.Getenv("WEKNORA_REDIS_OP_TIMEOUT_MS")); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 {
			return parsed
		}
	}
	return defaultRedisOpTimeoutMs
}

func getAsynqRedisClientOpt() *asynq.RedisClientOpt {
	db := 0
	if dbStr := os.Getenv("REDIS_DB"); dbStr != "" {
		if parsed, err := strconv.Atoi(dbStr); err == nil {
			db = parsed
		}
	}
	timeoutMs := readRedisOpTimeoutMs()
	opt := &asynq.RedisClientOpt{
		Addr:        os.Getenv("REDIS_ADDR"),
		Username:    os.Getenv("REDIS_USERNAME"),
		Password:    os.Getenv("REDIS_PASSWORD"),
		ReadTimeout: time.Duration(timeoutMs) * time.Millisecond,
		// Writes are typically more sensitive to congestion than reads
		// (RESP pipelining, BRPOPLPUSH on Asynq dequeue), so we keep
		// WriteTimeout slightly larger to absorb head-of-line stalls.
		WriteTimeout: time.Duration(timeoutMs*2) * time.Millisecond,
		DB:           db,
		TLSConfig:    common.RedisTLSConfig(),
	}
	return opt
}

// NewAsyncqClient connects to Redis and returns a client for submitting tasks.
func NewAsyncqClient(key AsynqSigningKey) (*SignedTaskClient, error) {
	if len(key) == 0 {
		return nil, errors.New("missing Redis task signing key")
	}
	opt := getAsynqRedisClientOpt()
	client := asynq.NewClient(opt)
	if err := client.Ping(); err != nil {
		_ = client.Close()
		return nil, err
	}
	return &SignedTaskClient{client: client, key: key}, nil
}

// wikiIngestRetryDelay is a fixed, short backoff for wiki ingest lock
// conflicts. Must be slightly longer than the active-lock TTL's worst-case
// "just got set" window so the retry is highly likely to succeed without
// burning through retries; but short enough that users don't feel the stall.
const wikiIngestRetryDelay = 15 * time.Second

// asynqRetryDelayFunc customizes per-task retry backoff.
//
// Default asynq backoff is exponential (≈10s, 40s, 90s, 2.5m, ...), which
// is appropriate for transient errors like remote HTTP failures. But for
// wiki ingest lock conflicts (ErrWikiIngestConcurrent), exponential
// backoff is harmful: a freshly orphaned lock expires in ≤60s, so a 15s
// fixed retry virtually guarantees the next attempt succeeds. Without
// this override, a crash-restart cycle can leave a KB unable to make
// progress for 7–10 minutes while the orphan lock expires AND the retry
// schedule catches up.
func asynqRetryDelayFunc(n int, e error, t *asynq.Task) time.Duration {
	if errors.Is(e, service.ErrWikiIngestConcurrent) {
		return wikiIngestRetryDelay
	}
	return ingestionRetryDelay(asynq.DefaultRetryDelayFunc(n, e, t), e, t)
}

// maxIngestionRetryAfter bounds provider-directed delays. A bad header must
// not hold Lite's in-process pending task or the Redis retry queue indefinitely.
// Five minutes also stays well within the stalled-knowledge sweep threshold.
const maxIngestionRetryAfter = 5 * time.Minute

// ingestionRetryDelay uses a bounded provider delay when a 429 reaches the
// task executor. The existing backoff remains the floor. Hints longer than
// maxIngestionRetryAfter are capped; this is not rate pacing within a task.
// Restrict the policy to background document/manual/FAQ imports, leaving
// interactive attachments and unrelated tasks on their retry schedules.
func ingestionRetryDelay(backoff time.Duration, err error, task *asynq.Task) time.Duration {
	if task == nil {
		return backoff
	}
	switch task.Type() {
	case types.TypeDocumentProcess, types.TypeManualProcess, types.TypeFAQImport:
		var httpErr *api.HTTPError
		if errors.As(err, &httpErr) && httpErr != nil && httpErr.StatusCode == http.StatusTooManyRequests {
			return max(backoff, min(httpErr.RetryAfter(), maxIngestionRetryAfter))
		}
	}
	return backoff
}

// Worker defaults live in types so server construction and runtime reporting
// cannot drift. The upstream budget is divided without increasing historical
// total capacity; Wiki remains separate because its model-heavy workload has a
// different provider-capacity profile.

// asynqShutdownTimeout bounds how long each Asynq worker pool waits for
// active tasks during Shutdown before returning unfinished tasks to Redis for
// another replica to pick up. Matched to ResourceCleaner's step budget (5s)
// so all 6 pools drain in parallel within a single termination grace slice.
const asynqShutdownTimeout = 5 * time.Second

// newAsynqServer builds an asynq server bound to a specific queue set and
// concurrency. Every worker pool uses it so Redis options and retry-delay
// policy stay consistent across the topology.
func newAsynqServer(concurrency int, queues map[string]int) *asynq.Server {
	opt := getAsynqRedisClientOpt()
	return asynq.NewServer(
		opt,
		asynq.Config{
			Concurrency:     concurrency,
			Queues:          queues,
			RetryDelayFunc:  asynqRetryDelayFunc,
			ShutdownTimeout: asynqShutdownTimeout,
		},
	)
}

func taskActivity(ctx context.Context, t *asynq.Task, id string) context.Context {
	var probe struct {
		runtimeTaskPayloadProbe
		Activity *types.ModelActivity `json:"model_activity"`
	}
	_ = json.Unmarshal(t.Payload(), &probe)
	var a types.ModelActivity
	if probe.Activity != nil {
		a = *probe.Activity
	}
	if probe.KnowledgeBaseID != "" {
		a.KBID, a.KBOwner = probe.KnowledgeBaseID, probe.TenantID
	} else if probe.KBID != "" {
		a.KBID, a.KBOwner = probe.KBID, probe.TenantID
	}
	if probe.KnowledgeID != "" {
		a.DocumentID = probe.KnowledgeID
	}
	if probe.DataSourceID != "" {
		a.DataSourceID = probe.DataSourceID
	}
	if a.TaskID == "" {
		a.TaskID = probe.TaskID
		if a.TaskID == "" {
			a.TaskID = id
		}
	}
	if probe.SyncLogID != "" {
		a.TaskID = probe.SyncLogID
	}
	switch t.Type() {
	case types.TypeWikiIngest, types.TypeWikiFinalize:
		// These jobs may combine several documents. Do not charge them all
		// to the initiator of the first item in a batch.
		a = types.ModelActivity{Source: "wiki", KBID: a.KBID, KBOwner: a.KBOwner, TaskID: id}
	case types.TypeMemoryExtract:
		if a.Source != "shared" {
			a.Source = "memory"
		}
	default:
		if a.Source == "" {
			a.Source = "ingestion"
		}
	}
	return types.WithModelActivity(types.WithBackgroundTask(ctx), a)
}

// backgroundTaskMiddleware tags every task's context as a background worker
// execution (types.WithBackgroundTask) so the per-model chat concurrency
// governor applies to ingestion/enrichment LLM calls but not to interactive
// user-facing chat.
func backgroundTaskMiddleware() asynq.MiddlewareFunc {
	return func(next asynq.Handler) asynq.Handler {
		return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
			id, _ := asynq.GetTaskID(ctx)
			return next.ProcessTask(taskActivity(ctx, t, id), t)
		})
	}
}

func resolveWorkerPoolConcurrency(svc interfaces.SystemSettingService) types.WorkerPoolConcurrency {
	if svc == nil {
		return types.DefaultWorkerPoolConcurrency()
	}
	ctx := context.Background()
	return types.ResolveWorkerPoolConcurrency(func(key, env string, fallback int) int {
		value := svc.GetInt(ctx, key, env, int64(fallback))
		return int(value)
	})
}

// NewCoreAsynqServer runs document and manual parsing with guaranteed capacity.
func NewCoreAsynqServer(svc interfaces.SystemSettingService) *asynq.Server {
	allocation := resolveWorkerPoolConcurrency(svc)
	log.Printf("asynq core-pool server starting with concurrency=%d total_upstream=%d redis_op_timeout=%dms",
		allocation.Core, allocation.UpstreamTotal(), readRedisOpTimeoutMs())
	return newAsynqServer(allocation.Core, types.QueueWeightsForPool(types.WorkerPoolCore))
}

// NewPostProcessAsynqServer reserves capacity for the lightweight but
// latency-sensitive fan-out stage. It cannot be trapped behind a burst of
// long-running document parses in QueueDefault.
func NewPostProcessAsynqServer(svc interfaces.SystemSettingService) *asynq.Server {
	allocation := resolveWorkerPoolConcurrency(svc)
	log.Printf("asynq postprocess-pool server starting with concurrency=%d total_upstream=%d",
		allocation.PostProcess, allocation.UpstreamTotal())
	return newAsynqServer(allocation.PostProcess, types.QueueWeightsForPool(types.WorkerPoolPostProcess))
}

// NewEnrichmentAsynqServer runs high-fanout summary, multimodal, graph, and
// question generation without consuming core parsing capacity.
func NewEnrichmentAsynqServer(svc interfaces.SystemSettingService) *asynq.Server {
	allocation := resolveWorkerPoolConcurrency(svc)
	log.Printf("asynq enrichment-pool server starting with concurrency=%d total_upstream=%d",
		allocation.Enrichment, allocation.UpstreamTotal())
	return newAsynqServer(allocation.Enrichment, types.QueueWeightsForPool(types.WorkerPoolEnrichment))
}

// NewMaintenanceAsynqServer runs connector sync, cleanup, deletion, and batch
// dispatch work. QueueMaintenance keeps the legacy Redis name "low", so old
// tasks are drained safely during rolling upgrades.
func NewMaintenanceAsynqServer(svc interfaces.SystemSettingService) *asynq.Server {
	allocation := resolveWorkerPoolConcurrency(svc)
	log.Printf("asynq maintenance-pool server starting with concurrency=%d total_upstream=%d",
		allocation.Maintenance, allocation.UpstreamTotal())
	return newAsynqServer(allocation.Maintenance, types.QueueWeightsForPool(types.WorkerPoolMaintenance))
}

// NewSharedAsynqServer is the elastic tier. Asynq dequeue is atomic, so it is
// safe for this server and the dedicated servers to subscribe to the same
// queues: every task is still executed by exactly one worker.
func NewSharedAsynqServer(svc interfaces.SystemSettingService) *asynq.Server {
	allocation := resolveWorkerPoolConcurrency(svc)
	log.Printf("asynq shared-pool server starting with concurrency=%d total_upstream=%d",
		allocation.Shared, allocation.UpstreamTotal())
	return newAsynqServer(allocation.Shared, types.QueueWeightsForSharedPool())
}

// NewWikiAsynqServer builds the dedicated wiki pool: QueueWiki only. It runs
// the shared handler mux but only ever pulls wiki tasks, so its concurrency
// budget (WEKNORA_WIKI_ASYNQ_CONCURRENCY, default 8) is spent exclusively on
// wiki generation. This is the hard capacity isolation that prevents the parse
// pipeline from starving wiki (and vice-versa) during concurrent uploads.
func NewWikiAsynqServer(svc interfaces.SystemSettingService) *asynq.Server {
	concurrency := resolveWorkerPoolConcurrency(svc).Wiki
	log.Printf("asynq wiki-pool server starting with concurrency=%d", concurrency)
	return newAsynqServer(concurrency, types.QueueWeightsForPool(types.WorkerPoolWiki))
}

// RunAsynqServer registers all background task handlers on a shared ServeMux,
// starts every configured Asynq worker pool non-blockingly, binds them to the
// controller, and registers a parallel shutdown hook with ResourceCleaner.
func RunAsynqServer(params AsynqTaskParams) (*asynq.ServeMux, error) {
	if len(params.SigningKey) == 0 {
		return nil, errors.New("missing Redis task signing key")
	}
	mux := asynq.NewServeMux()
	// Even the dead-letter callback can update tenant data. Authenticate
	// before any application middleware reads the task or trusts its scope.
	mux.Use(verifyTaskSignature(params.SigningKey))

	// Install the dead-letter middleware next so it sees the raw error
	// returned by the handler, before any other middleware that might
	// transform it. The middleware records one task_dead_letters row per
	// task that exhausts its retry budget — operators can then SQL-query
	// failures by task type, scope, or tenant without scraping logs.
	// Best-effort: a DB failure is logged and swallowed; the original task
	// error always propagates upstream to asynq for retry/archival.
	//
	// The callback flips Knowledge.parse_status to "failed" the moment a
	// document-related task exhausts its retry budget. Without this hook,
	// a permanently-failing task left its parent knowledge stranded in
	// "processing" until housekeeping cron caught it minutes later — the
	// UI signal users actually see.
	knowledgeFailer := newDeadLetterKnowledgeFailer(params.KnowledgeService, params.SpanTracker)
	mux.Use(asynqdl.MiddlewareWithCallback(params.DeadLetterRepo, knowledgeFailer))
	mux.Use(asynqdl.RecoverMiddleware())

	// Mark every asynq worker execution as a background task so the chat
	// concurrency governor throttles ingestion/enrichment LLM traffic while
	// leaving user-facing interactive chat ungated. Installed early so all
	// downstream handlers (and their model calls) inherit the flag.
	mux.Use(backgroundTaskMiddleware())

	// Install Langfuse middleware BEFORE handler registration so every task
	// type is automatically wrapped. When Langfuse is disabled the middleware
	// is a pass-through; when enabled it resumes the upstream HTTP trace (if
	// the payload carries one) or opens a standalone trace, then wraps the
	// handler execution in a SPAN so all child generations (embedding / VLM /
	// chat / rerank / ASR) nest correctly in the Langfuse UI.
	mux.Use(langfuse.AsynqMiddleware())

	// Register extract handlers - router will dispatch to appropriate handler
	mux.HandleFunc(types.TypeChunkExtract, params.ChunkExtractor.Handle)
	mux.HandleFunc(types.TypeDataTableSummary, params.DataTableSummary.Handle)

	// Register document processing handler
	mux.HandleFunc(types.TypeDocumentProcess, params.KnowledgeService.ProcessDocument)
	mux.HandleFunc(types.TypeTemporaryDocumentProcess, params.TemporaryDocument.Process)

	// Register manual knowledge processing handler (cleanup + re-indexing)
	mux.HandleFunc(types.TypeManualProcess, params.KnowledgeService.ProcessManualUpdate)

	// Register FAQ import handler (includes dry run mode)
	mux.HandleFunc(types.TypeFAQImport, params.KnowledgeService.ProcessFAQImport)

	// Register question generation handler
	mux.HandleFunc(types.TypeQuestionGeneration, params.KnowledgeService.ProcessQuestionGeneration)

	// Register summary generation handler
	mux.HandleFunc(types.TypeSummaryGeneration, params.KnowledgeService.ProcessSummaryGeneration)

	// Register KB clone handler
	mux.HandleFunc(types.TypeKBClone, params.KnowledgeService.ProcessKBClone)

	// Register knowledge move handler
	mux.HandleFunc(types.TypeKnowledgeMove, params.KnowledgeService.ProcessKnowledgeMove)

	// Register knowledge list delete handler
	mux.HandleFunc(types.TypeKnowledgeListDelete, params.KnowledgeService.ProcessKnowledgeListDelete)

	// Register knowledge list reparse handler
	mux.HandleFunc(types.TypeKnowledgeListReparse, params.KnowledgeService.ProcessKnowledgeListReparse)
	mux.HandleFunc(types.TypeKnowledgeListReembed, params.KnowledgeService.ProcessKnowledgeListReembed)

	// Register index delete handler
	mux.HandleFunc(types.TypeIndexDelete, params.TagService.ProcessIndexDelete)

	// Register KB delete handler
	mux.HandleFunc(types.TypeKBDelete, params.KnowledgeBaseService.ProcessKBDelete)

	// Register image multimodal handler
	mux.HandleFunc(types.TypeImageMultimodal, params.ImageMultimodal.Handle)

	// Register knowledge post process handler
	mux.HandleFunc(types.TypeKnowledgePostProcess, params.KnowledgePostProcess.Handle)
	mux.HandleFunc(types.TypeKnowledgeAutoTag, params.KnowledgeAutoTag.Handle)
	mux.HandleFunc(types.TypeKnowledgeBaseProfile, params.KnowledgeBaseProfile.Handle)

	// Register data source sync handler
	mux.HandleFunc(types.TypeDataSourceSync, params.DataSourceService.ProcessSync)

	// Register wiki ingest handler + the debounced KB-global finalize handler.
	// Both route to the same dispatch (WikiIngest.Handle switches on task type)
	// and both land on QueueWiki, so the dedicated wiki pool serves them.
	mux.HandleFunc(types.TypeWikiIngest, params.WikiIngest.Handle)
	mux.HandleFunc(types.TypeWikiFinalize, params.WikiIngest.Handle)

	// Register long-term memory distillation handler
	mux.HandleFunc(types.TypeMemoryExtract, params.MemoryService.Handle)

	// Start every pool non-blockingly via Start (not Run, which installs a
	// competing OS signal handler and races cmd/server/main.go on SIGTERM).
	// Shared and dedicated servers intentionally overlap; Redis dequeue is
	// atomic, so each task still executes once.
	pools := []namedAsynqServer{
		{name: "core-pool", srv: params.CoreServer},
		{name: "postprocess-pool", srv: params.PostProcessServer},
		{name: "enrichment-pool", srv: params.EnrichmentServer},
		{name: "maintenance-pool", srv: params.MaintenanceServer},
		{name: "shared-pool", srv: params.SharedServer},
		{name: "wiki-pool", srv: params.WikiServer},
	}
	started := make([]namedAsynqServer, 0, len(pools))
	for _, p := range pools {
		if p.srv == nil {
			continue
		}
		if err := p.srv.Start(mux); err != nil {
			shutdownAsynqServers(started)
			return nil, fmt.Errorf("start %s asynq server: %w", p.name, err)
		}
		started = append(started, p)
	}
	if params.Controller != nil {
		params.Controller.setPools(started)
	}
	if params.ResourceCleaner != nil && len(started) > 0 {
		params.ResourceCleaner.RegisterWithName("AsynqServers", func() error {
			shutdownAsynqServers(started)
			return nil
		})
	}
	return mux, nil
}

type namedAsynqServer struct {
	name string
	srv  *asynq.Server
}

// shutdownAsynqServers drains all started worker pools concurrently so their
// ShutdownTimeout budgets overlap rather than stacking sequentially.
func shutdownAsynqServers(pools []namedAsynqServer) {
	var wg sync.WaitGroup
	for _, p := range pools {
		if p.srv == nil {
			continue
		}
		wg.Add(1)
		go func(srv *asynq.Server) {
			defer wg.Done()
			srv.Shutdown()
		}(p.srv)
	}
	wg.Wait()
}

// deadLetterKnowledgePayload extracts only the field we need from any
// document-related asynq payload. Kept narrow so we don't accidentally
// depend on the full payload schema and survive future field churn.
type deadLetterKnowledgePayload struct {
	TenantID        uint64 `json:"tenant_id"`
	KnowledgeBaseID string `json:"knowledge_base_id"`
	KnowledgeID     string `json:"knowledge_id,omitempty"`
	// Attempt threads through DocumentProcess / ManualProcess /
	// KnowledgePostProcess payloads (added when span tracking shipped)
	// — extracted here so the dead-letter callback can also close the
	// matching root span as failed. Older in-flight payloads without
	// this field decode as 0 and the tracker call no-ops.
	Attempt int `json:"attempt,omitempty"`
}

// taskTypesAffectingKnowledgeStatus enumerates the asynq task types whose
// dead-letter event should flip the parent Knowledge to "failed". Only
// terminal task types are listed here:
//
//   - TypeDocumentProcess: the entry point of the parsing pipeline.
//   - TypeImageMultimodal: a single image hitting dead-letter would have
//     been counted by isFinalAsynqAttempt (see image_multimodal.go), so
//     the parent might still complete via remaining images. We DO NOT mark
//     the parent failed for this case — finalize-on-last-attempt already
//     ensures progress.
//   - TypeKnowledgePostProcess: terminal stage; failure here strands the
//     knowledge in "processing".
//   - TypeManualProcess: same shape as DocumentProcess for re-indexing.
//
// Question/Summary generation are NOT included: they run after parse_status
// has already become "completed" and have their own status fields.
var taskTypesAffectingKnowledgeStatus = map[string]struct{}{
	types.TypeDocumentProcess:      {},
	types.TypeKnowledgePostProcess: {},
	types.TypeManualProcess:        {},
}

// newDeadLetterKnowledgeFailer returns the callback wired into the asynq
// dead-letter middleware. When a document-related task exhausts its retry
// budget, this callback marks the corresponding Knowledge row as failed so
// the UI surfaces the error instead of a perpetual spinner.
//
// All work is best-effort: missing payload, missing knowledge_id, or DB
// errors are logged and swallowed. The dead-letter record is the source of
// truth — this is purely a UX shortcut so users don't wait for the
// housekeeping cron's next sweep.
func newDeadLetterKnowledgeFailer(ks interfaces.KnowledgeService, tracker service.SpanTracker) asynqdl.OnDeadLetter {
	if ks == nil {
		return nil
	}
	repo := ks.GetRepository()
	if repo == nil {
		return nil
	}
	return func(ctx context.Context, t *asynq.Task, taskErr error) {
		if t == nil || taskErr == nil || errors.Is(taskErr, asynq.SkipRetry) {
			return
		}
		if t.Type() == types.TypeKnowledgeListDelete {
			markKnowledgeListDeleteFailed(ctx, repo, t, taskErr)
			return
		}
		if _, ok := taskTypesAffectingKnowledgeStatus[t.Type()]; !ok {
			// Only exhaustion of the final legacy handoff strands the
			// parent. An individual model failure still counts as settled.
			if t.Type() != types.TypeImageMultimodal || !errors.Is(taskErr, service.ErrImagePostProcessHandoff) {
				return
			}
		}
		var probe deadLetterKnowledgePayload
		if err := json.Unmarshal(t.Payload(), &probe); err != nil || probe.KnowledgeID == "" ||
			probe.KnowledgeBaseID == "" ||
			probe.TenantID == 0 {
			return
		}
		row, err := repo.GetKnowledgeByID(ctx, probe.TenantID, probe.KnowledgeID)
		if err != nil || row == nil || row.ID != probe.KnowledgeID || row.TenantID != probe.TenantID ||
			row.KnowledgeBaseID != probe.KnowledgeBaseID {
			return
		}
		switch row.ParseStatus {
		case types.ParseStatusPending, types.ParseStatusProcessing, types.ParseStatusFinalizing:
		default:
			return
		}
		// The row belongs to a newer run (a reparse cancelled this task or
		// raced it): failing it would kill a run that is still healthy.
		if tracker != nil && probe.Attempt > 0 &&
			tracker.LatestAttempt(ctx, probe.KnowledgeID) > probe.Attempt {
			logger.Infof(ctx, "dead-letter callback: attempt %d of knowledge %s superseded, leaving row alone",
				probe.Attempt, probe.KnowledgeID)
			return
		}
		errMsg := truncateKnowledgeErrorMessage("task " + t.Type() + " exhausted retries: " + taskErr.Error())
		if store, ok := repo.(repository.KnowledgeIndexStore); ok {
			var failed bool
			failed, err = store.FailExhaustedParse(ctx, row, probe.Attempt, errMsg)
			if err == nil && !failed {
				return
			}
		} else {
			after := *row
			after.ParseStatus = types.ParseStatusFailed
			after.ErrorMessage = errMsg
			err = repo.UpdateKnowledgeForTransfer(ctx, row, &after)
		}
		if err != nil {
			logger.Warnf(
				ctx,
				"dead-letter callback: knowledge %s changed or failed to update: %v",
				probe.KnowledgeID,
				err,
			)
			return
		}
		// Close the matching root span so the timeline stops showing
		// "进行中" after dead-letter exhaustion. Best-effort: nil
		// tracker / missing attempt / missing root all no-op cleanly.
		if tracker != nil && probe.Attempt > 0 {
			tracker.FinalizeAttempt(ctx, probe.KnowledgeID, probe.Attempt,
				types.SpanStatusFailed, nil, "TASK_TIMEOUT", errMsg)
		}
		logger.Infof(ctx, "dead-letter callback: marked knowledge %s as failed (task=%s)", probe.KnowledgeID, t.Type())
	}
}

// truncateKnowledgeErrorMessage caps msg at 8KB, the same cap the dead-letter
// row uses for last_error. The cut backs off to a rune boundary because a
// partial multi-byte rune is invalid UTF-8, which PostgreSQL rejects, leaving
// the knowledge stuck in its in-flight status.
func truncateKnowledgeErrorMessage(msg string) string {
	const maxLen = 8192
	if len(msg) <= maxLen {
		return msg
	}
	cut := maxLen
	for cut > 0 && !utf8.RuneStart(msg[cut]) {
		cut--
	}
	return msg[:cut]
}

func markKnowledgeListDeleteFailed(
	ctx context.Context,
	repo interfaces.KnowledgeRepository,
	t *asynq.Task,
	taskErr error,
) {
	// A rejected scope must not gain a side effect through the failure path.
	if errors.Is(taskErr, asynq.SkipRetry) {
		return
	}
	var payload types.KnowledgeListDeletePayload
	if err := json.Unmarshal(t.Payload(), &payload); err != nil || payload.TenantID == 0 ||
		len(payload.KnowledgeIDs) == 0 {
		return
	}
	if payload.KnowledgeBaseID == "" {
		rows, err := repo.GetKnowledgeBatch(ctx, payload.TenantID, payload.KnowledgeIDs)
		if err != nil || len(rows) == 0 {
			return
		}
		for _, row := range rows {
			if row == nil || row.TenantID != payload.TenantID || row.KnowledgeBaseID == "" ||
				(payload.KnowledgeBaseID != "" && payload.KnowledgeBaseID != row.KnowledgeBaseID) {
				return
			}
			payload.KnowledgeBaseID = row.KnowledgeBaseID
		}
	}

	errMsg := truncateKnowledgeErrorMessage("delete task exhausted retries: " + taskErr.Error())
	for _, knowledgeID := range payload.KnowledgeIDs {
		if knowledgeID == "" {
			continue
		}
		updated, err := repo.UpdateActiveDeletingKnowledgeColumns(
			ctx,
			payload.TenantID,
			payload.KnowledgeBaseID,
			knowledgeID,
			map[string]interface{}{
				"parse_status":  types.ParseStatusFailed,
				"error_message": errMsg,
			},
		)
		if err != nil {
			logger.Warnf(ctx, "dead-letter callback: failed to mark delete failure for knowledge %s: %v", knowledgeID, err)
			continue
		}
		if !updated {
			logger.Infof(ctx, "dead-letter callback: skipped marking knowledge %s after delete task exhaustion because it is no longer active deleting", knowledgeID)
			continue
		}
		logger.Infof(ctx, "dead-letter callback: marked knowledge %s as failed after delete task exhausted retries", knowledgeID)
	}
}
