package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/agent"
	apprepo "github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"golang.org/x/sync/errgroup"
)

// followUpTriggerCount estimates useful new work from claimable documents and
// running slots. reserveFollowUpTasks additionally bounds all outstanding
// follow-ups (scheduled, queued, running and retrying) across batch completions.
// The +1 allows the completing batch to replace itself before releasing its slot.
func followUpTriggerCount(pending, batchSize, activeSlots, maxInflight int) int {
	if pending <= 0 || batchSize <= 0 {
		return 0
	}
	batchesNeeded := (pending + batchSize - 1) / batchSize
	if activeSlots < 0 || maxInflight <= 1 {
		return 1
	}
	freeSlots := maxInflight - activeSlots + 1 // caller's slot releases on return
	if freeSlots < 1 {
		freeSlots = 1
	}
	return min(batchesNeeded, freeSlots)
}

// scheduleFollowUp replenishes the KB's bounded supply of follow-up tasks.
// Lite mode and rate-limited completions request only one successor. A 429
// delays this batch's successor; it does not pause other batches in the KB.
func (s *wikiIngestService) scheduleFollowUp(
	ctx context.Context,
	payload WikiIngestPayload,
	delay time.Duration,
	batchSize, maxInflight int,
	rateLimited bool,
) bool {
	if s.pendingRepo == nil {
		return false
	}
	count, err := s.pendingRepo.PendingCount(ctx, wikiTaskType, wikiTaskScope, payload.KnowledgeBaseID)
	if err != nil || count == 0 {
		return false
	}

	if s.redisClient != nil {
		if counter, ok := s.pendingRepo.(interfaces.TaskPendingOpsClaimableCounter); ok {
			count, err = counter.ClaimableCount(ctx, wikiTaskType, wikiTaskScope,
				payload.KnowledgeBaseID, time.Now().Add(-wikiClaimLifetime()))
			if err != nil {
				logger.Warnf(ctx, "wiki ingest: claimable count failed: %v", err)
				return s.scheduleFollowUpRecheck(ctx, payload)
			}
			if count == 0 {
				return s.scheduleStaleClaimRecheck(ctx, payload)
			}
		}
		// ClaimBatch caps the number of distinct keys at 1000.
		batchSize = min(batchSize, 1000)
	}

	// activeSlots stays -1 (unknown → single follow-up) in Lite mode and on
	// a rate-limited exit.
	activeSlots := -1
	if !rateLimited {
		activeSlots = s.activeInflightSlots(ctx, payload.KnowledgeBaseID)
	}
	n := followUpTriggerCount(int(count), batchSize, activeSlots, maxInflight)

	var taskIDs []string
	if s.redisClient != nil {
		taskIDs, err = s.reserveFollowUpTasks(ctx, payload.KnowledgeBaseID, n, maxInflight)
		if err != nil {
			logger.Warnf(ctx, "wiki ingest: follow-up reservation failed: %v", err)
			// Keep the pre-fan-out behavior while Redis is unavailable.
			n = 1
		} else {
			n = len(taskIDs)
			if n == 0 {
				return s.scheduleFollowUpRecheck(ctx, payload)
			}
		}
	}
	logger.Infof(ctx, "wiki ingest: %d claimable documents for KB %s, scheduling %d follow-up(s) in %s",
		count, payload.KnowledgeBaseID, n, delay)

	langfuse.InjectTracing(ctx, &payload)
	payloadBytes, _ := json.Marshal(payload)
	scheduled := false
	needsRecheck := false
	for i := 0; i < n; i++ {
		opts := []asynq.Option{
			asynq.Queue(types.QueueWiki),
			asynq.MaxRetry(wikiIngestMaxRetry),
			asynq.Timeout(WikiIngestTimeout()),
			asynq.ProcessIn(delay),
		}
		if len(taskIDs) > 0 {
			opts = append(opts, asynq.TaskID(taskIDs[i]))
		}
		t := asynq.NewTask(types.TypeWikiIngest, payloadBytes, opts...)
		if _, err := s.task.Enqueue(t); err != nil {
			logger.Warnf(ctx, "wiki ingest: follow-up enqueue %d/%d failed: %v", i+1, n, err)
			// A timeout may mean the enqueue succeeded. Keep its reservation
			// until reconciliation can establish the actual queue state.
			needsRecheck = true
			continue
		}
		scheduled = true
	}
	if needsRecheck {
		scheduled = s.scheduleFollowUpRecheck(ctx, payload) || scheduled
	}
	return scheduled
}

// newWikiBatchContext builds the per-run lazy fetchers used by both the ingest
// batch and the debounced finalize task. These replace the legacy pre-batch
// ListAllPages dump: instead of pulling ~100MB of rows up front (and walking
// them several more times), callers pay only for the slugs / knowledge ids they
// actually reach for. Cache hits keep repeat lookups within a single run free.
// The cache is per-call (goroutine-safe via fetchMu), so each task gets a fresh,
// isolated view.
func (s *wikiIngestService) newWikiBatchContext(
	kbID string,
	wikiConfig *types.WikiConfig,
) *WikiBatchContext {
	var (
		fetchMu         sync.Mutex
		slugTitleCache  = make(map[string]string) // slug -> title; "" = known-missing
		summaryKIDCache = make(map[string]string) // kid -> content; "" = known-missing
	)

	resolveSlugs := func(ctx context.Context, slugs []string) map[string]string {
		// Filter to the slugs we don't already have cached.
		fetchMu.Lock()
		need := slugs[:0:0]
		for _, slug := range slugs {
			if _, ok := slugTitleCache[slug]; ok {
				continue
			}
			need = append(need, slug)
		}
		fetchMu.Unlock()

		if len(need) > 0 {
			pages, err := s.wikiService.ListBySlugs(ctx, kbID, need)
			if err != nil {
				logger.Warnf(ctx, "wiki ingest: ListBySlugs(%d slugs) failed: %v", len(need), err)
			}
			fetchMu.Lock()
			for _, slug := range need {
				if p, ok := pages[slug]; ok && p != nil {
					if p.Status == types.WikiPageStatusArchived || p.PageType == types.WikiPageTypeIndex {
						// Treat archived / system pages as missing from the
						// title-resolution map: cleanDeadLinks shouldn't link
						// to them or surface them as cross-link candidates.
						slugTitleCache[slug] = ""
						continue
					}
					slugTitleCache[slug] = p.Title
				} else {
					slugTitleCache[slug] = ""
				}
			}
			fetchMu.Unlock()
		}

		out := make(map[string]string, len(slugs))
		fetchMu.Lock()
		for _, slug := range slugs {
			if title := slugTitleCache[slug]; title != "" {
				out[slug] = title
			}
		}
		fetchMu.Unlock()
		return out
	}

	resolveSummaries := func(ctx context.Context, kids []string) map[string]string {
		fetchMu.Lock()
		need := kids[:0:0]
		for _, kid := range kids {
			if _, ok := summaryKIDCache[kid]; ok {
				continue
			}
			need = append(need, kid)
		}
		fetchMu.Unlock()

		if len(need) > 0 {
			contents, err := s.wikiService.ListSummariesByKnowledgeIDs(ctx, kbID, need)
			if err != nil {
				logger.Warnf(ctx, "wiki ingest: ListSummariesByKnowledgeIDs(%d kids) failed: %v", len(need), err)
			}
			fetchMu.Lock()
			for _, kid := range need {
				if c, ok := contents[kid]; ok && c != "" {
					summaryKIDCache[kid] = c
				} else {
					summaryKIDCache[kid] = ""
				}
			}
			fetchMu.Unlock()
		}

		out := make(map[string]string, len(kids))
		fetchMu.Lock()
		for _, kid := range kids {
			if content := summaryKIDCache[kid]; content != "" {
				out[kid] = content
			}
		}
		fetchMu.Unlock()
		return out
	}

	granularity := types.WikiExtractionStandard
	contentInstructions := ""
	extractionInstructions := ""
	maxPagesPerIngest := 0
	if wikiConfig != nil {
		granularity = wikiConfig.ExtractionGranularity.Normalize()
		contentInstructions = wikiConfig.ContentInstructions
		extractionInstructions = wikiConfig.ExtractionInstructions
		maxPagesPerIngest = wikiConfig.MaxPagesPerIngest
	}
	return &WikiBatchContext{
		MaxPagesPerIngest: maxPagesPerIngest,
		SlugTitle: func(ctx context.Context, slug string) string {
			m := resolveSlugs(ctx, []string{slug})
			return m[slug]
		},
		SlugTitleMany: resolveSlugs,
		SummaryContentByKnowledgeID: func(ctx context.Context, kid string) string {
			m := resolveSummaries(ctx, []string{kid})
			return m[kid]
		},
		ExtractionGranularity:  granularity,
		ContentInstructions:    contentInstructions,
		ExtractionInstructions: extractionInstructions,
	}
}

func (s *wikiIngestService) ProcessWikiIngest(ctx context.Context, t *asynq.Task) (retErr error) {
	ctx = context.WithValue(ctx, wikiSkipSourceNotesKey{}, true)
	taskStartedAt := time.Now()
	// Leave room for claim release and terminal accounting before Asynq
	// revokes the lease. Hold the slot on the parent until cleanup returns.
	delivery, stopDelivery := context.WithTimeout(ctx, WikiIngestTimeout())
	defer stopDelivery()
	ctx = delivery
	retryCount, _ := asynq.GetRetryCount(ctx)
	maxRetry, _ := asynq.GetMaxRetry(ctx)

	var payload WikiIngestPayload
	exitStatus := "success"
	mode := "redis"
	pendingOpsCount := 0
	ingestOps := 0
	retractOps := 0
	ingestSucceeded := 0
	ingestFailed := 0
	retractHandled := 0
	followUpScheduled := false
	totalPagesAffected := 0
	finalizeRowsFailed := 0
	docPreview := make([]string, 0, 6)
	// Tunables resolved from KB.WikiConfig once we've loaded the KB.
	// Captured up here so the deferred stats log can observe them
	// regardless of which exit path we took. (Index-intro rebuild moved to
	// the debounced wiki:finalize task in Phase 1, so it's logged there, not
	// here; the exclusive per-KB lock was removed in Phase 3.)
	loggedBatchSize := 0
	loggedMapPar := 0
	loggedReducePar := 0
	loggedMaxInflight := 0

	defer func() {
		if retErr != nil && exitStatus == "success" {
			exitStatus = "failed"
		}
		logger.Infof(
			ctx,
			"wiki ingest stats: kb=%s tenant=%d retry=%d/%d status=%s elapsed=%s mode=%s pending_ops=%d "+
				"ops(ingest=%d,retract=%d) ingest(success=%d,failed=%d) retract_handled=%d pages(total=%d) "+
				"finalize_rows_failed=%d followup=%v "+
				"tunables(batch=%d,map_par=%d,reduce_par=%d,max_inflight=%d) preview=%s",
			payload.KnowledgeBaseID,
			payload.TenantID,
			retryCount,
			maxRetry,
			exitStatus,
			time.Since(taskStartedAt).Round(time.Millisecond),
			mode,
			pendingOpsCount,
			ingestOps,
			retractOps,
			ingestSucceeded,
			ingestFailed,
			retractHandled,
			totalPagesAffected,
			finalizeRowsFailed,
			followUpScheduled,
			loggedBatchSize,
			loggedMapPar,
			loggedReducePar,
			loggedMaxInflight,
			previewStringSlice(docPreview, 6),
		)
	}()

	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		exitStatus = "invalid_payload"
		return fmt.Errorf("wiki ingest: unmarshal payload: %w", err)
	}
	if !validWikiStartKnowledgeID(payload.KnowledgeID) {
		exitStatus = "invalid_payload"
		return errors.New("wiki ingest: invalid selected knowledge ID")
	}

	defer func() {
		if p := recover(); p != nil {
			// Asynq retries panics too: retain the outstanding reservation.
			panic(p)
		}
		if retErr == nil {
			s.releaseFollowUpTask(ctx, payload.KnowledgeBaseID)
		}
	}()

	// Inject context
	ctx = context.WithValue(ctx, types.TenantIDContextKey, payload.TenantID)
	if payload.Language != "" {
		ctx = context.WithValue(ctx, types.LanguageContextKey, payload.Language)
	}

	// A timed-out publication on the last attempt would otherwise archive
	// a document with all pages applied as a partial failure.
	settlementCtx, stopSettlement := wikiSettlementContext(ctx)
	defer stopSettlement()
	ctx, stopWork := wikiWorkContext(ctx, 30*time.Second, 10)
	defer stopWork()

	// A soft-deleted tenant owns no reachable workspace anymore; its KBs and
	// durable pending ops survive the deletion, so without this guard the
	// batch would keep issuing model requests (and finalize would rebuild
	// index pages) for a tenant nobody can see (#3593). Drop the KB's queue.
	if s.tenantIsDeleted(ctx, payload.TenantID) {
		exitStatus = "tenant_deleted"
		if err := s.clearDeletedKnowledgeBasePendingOps(ctx, payload.KnowledgeBaseID); err != nil {
			return fmt.Errorf("wiki ingest: clear deleted tenant queue: %w", err)
		}
		return nil
	}

	// Concurrency model (Phase 3):
	//
	//   - Standard (Redis) mode: NO exclusive per-KB lock. Multiple batches
	//     for the same KB may run at once, each claiming a DISJOINT set of
	//     rows via claimPendingList (below). This lets one KB's backlog fan
	//     out across the whole wiki worker pool instead of draining one
	//     5-doc batch at a time. Same-slug reduce safety is provided by
	//     withSlugLock, not by a batch-wide lock.
	//
	//   - Lite mode (no Redis, single process): keep the in-process
	//     liteLocks guard so exactly one batch per KB runs at a time. Lite
	//     targets small/local scale where serial-per-KB is simplest and the
	//     claiming machinery (which needs FOR UPDATE SKIP LOCKED) buys
	//     nothing.
	if s.redisClient == nil {
		mode = "lite"
		if _, loaded := s.liteLocks.LoadOrStore(payload.KnowledgeBaseID, struct{}{}); loaded {
			exitStatus = "active_lock_conflict"
			logger.Infof(ctx, "wiki ingest: another batch active for KB %s (lite lock), deferring to asynq retry", payload.KnowledgeBaseID)
			return ErrWikiIngestConcurrent
		}
		defer s.liteLocks.Delete(payload.KnowledgeBaseID)
	}

	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, payload.KnowledgeBaseID)
	if errors.Is(err, apprepo.ErrKnowledgeBaseNotFound) || (err == nil && kb == nil) {
		exitStatus = "kb_deleted"
		if cleanupErr := s.clearDeletedKnowledgeBasePendingOps(ctx, payload.KnowledgeBaseID); cleanupErr != nil {
			return fmt.Errorf("wiki ingest: clear deleted KB queue: %w", cleanupErr)
		}
		return nil
	}
	if err != nil {
		exitStatus = "get_kb_failed"
		return fmt.Errorf("wiki ingest: get KB: %w", err)
	}
	if !kb.IsWikiEnabled() {
		exitStatus = "kb_not_wiki_enabled"
		return s.releaseIngestForUnavailableWiki(ctx, kb.ID, "wiki disabled")
	}
	// 早结算只交接持久行；正常、取消和异常返回都统一调度一次全局整理。
	// 若发送触发器失败，空 ingest 的重试也会重新检查队列，不能因文档已消费而漏掉整理。
	if s.progressRepo != nil && s.pendingRepo != nil && s.task != nil {
		defer func() {
			finalizeCtx, cancel := wikiIngestCleanupContext(ctx)
			defer cancel()
			count, err := s.pendingRepo.PendingCount(
				finalizeCtx, wikiFinalizeTaskType, wikiTaskScope, payload.KnowledgeBaseID,
			)
			if err == nil && count > 0 {
				err = s.scheduleFinalize(finalizeCtx, payload)
			}
			if err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("wiki ingest: schedule persisted finalize: %w", err))
			}
		}()
	}
	if !kb.IsWikiAutoGenerateEnabled() {
		exitStatus = "auto_generation_disabled"
		if err := s.releaseIngestForUnavailableWiki(ctx, kb.ID, "automatic generation disabled"); err != nil {
			return err
		}
		// Source deletion already reconciles page references synchronously.
		// Its queued prose rewrites must not run later and overwrite manual pages.
		discarder, ok := s.pendingRepo.(interfaces.TaskPendingOpsDiscarder)
		if !ok {
			return errors.New("wiki manual mode requires unclaimed operation cleanup")
		}
		return discarder.DiscardUnclaimed(ctx, wikiTaskType, wikiTaskScope, kb.ID,
			WikiOpRetract, time.Now().Add(-wikiClaimLifetime()))
	}

	var synthesisModelID string
	if kb.WikiConfig != nil {
		synthesisModelID = kb.WikiConfig.SynthesisModelID
	}
	if synthesisModelID == "" {
		synthesisModelID = kb.SummaryModelID
	}
	var chatModel chat.Chat
	var modelErr error
	if synthesisModelID == "" {
		modelErr = ErrModelNotFound
	} else {
		chatModel, modelErr = s.modelService.GetChatModel(ctx, synthesisModelID)
	}
	if modelErr != nil && s.progressRepo == nil {
		exitStatus = "get_chat_model_failed"
		if errors.Is(modelErr, ErrModelNotFound) || isFinalAsynqAttempt(ctx) {
			return s.releaseIngestForUnavailableWiki(ctx, kb.ID, "synthesis model unavailable")
		}
		return fmt.Errorf("wiki ingest: get chat model: %w", modelErr)
	}

	// Resolve per-KB tunables once. WikiConfig.IngestBatchSize /
	// IngestMapParallel / IngestReduceParallel let operators on
	// 4w-document KBs raise the throughput knob (more docs per batch +
	// more concurrent LLM calls) without a code deploy. Zero falls back
	// to the historical defaults so existing KBs see no behaviour
	// change until they opt in.
	batchSize := kb.WikiConfig.IngestBatchSizeOrDefault(wikiMaxDocsPerBatch)
	mapParallel := kb.WikiConfig.IngestMapParallelOrDefault(10)
	reduceParallel := kb.WikiConfig.IngestReduceParallelOrDefault(10)
	loggedBatchSize = batchSize
	loggedMapPar = mapParallel
	loggedReducePar = reduceParallel

	lang := types.LanguageNameFromContext(ctx)

	// Per-KB in-flight cap (Phase 4, standard mode): keep one KB's bulk
	// import from monopolizing the shared wiki pool. If the KB is already at
	// its cap we schedule a coalesced retry and bail without claiming, so the
	// rows stay available for whichever running batch frees a slot first.
	maxInflight := kb.WikiConfig.IngestMaxInflightOrDefault(wikiInflightDefault)
	loggedMaxInflight = maxInflight
	releaseSlot, gotSlot := s.reserveInflightSlot(delivery, payload.KnowledgeBaseID, maxInflight)
	if !gotSlot {
		exitStatus = "inflight_cap"
		logger.Infof(ctx, "wiki ingest: KB %s at in-flight cap (%d), rescheduling", payload.KnowledgeBaseID, maxInflight)
		// Keep the shared per-KB capped-retry task KB-scoped rather than
		// pinning it to one operator-selected document.
		retryPayload := payload
		retryPayload.KnowledgeID = ""
		s.scheduleCappedRetry(ctx, retryPayload)
		return nil
	}
	defer releaseSlot()

	// 持久进度在两种部署模式下都先领取，再恢复计划；指定文档只限制领取范围。
	// 未启用持久进度时保留主线行为：指定文档按整组领取，普通 Lite 批次只窥视队列。
	var pendingOps []WikiPendingOp
	var peekedIDs []int64
	var loadErr error
	var progress *wikiProgressBatch
	if s.progressRepo != nil {
		pendingOps, peekedIDs, progress, loadErr = s.claimWikiProgressBatch(ctx, payload, batchSize)
	} else if payload.KnowledgeID != "" {
		claimer, ok := s.pendingRepo.(interfaces.TaskPendingOpsKnowledgeClaimer)
		if !ok {
			return errors.New("wiki ingest: selected document claims are unavailable")
		}
		rows, err := claimer.ClaimKnowledge(ctx, wikiTaskType, wikiTaskScope, payload.KnowledgeBaseID,
			payload.KnowledgeID, time.Now().Add(-wikiClaimLifetime()))
		loadErr = err
		if err == nil {
			pendingOps, peekedIDs = s.decodePendingRows(ctx, rows)
		}
	} else if s.redisClient != nil {
		pendingOps, peekedIDs, loadErr = s.claimPendingList(ctx, payload.KnowledgeBaseID, batchSize)
	} else {
		pendingOps, peekedIDs, loadErr = s.peekPendingList(ctx, payload.KnowledgeBaseID, batchSize)
	}
	if loadErr != nil {
		// Transient failure loading the pending list. Return an error so
		// asynq retries this trigger with backoff — acking here would strand
		// the queue until an unrelated upload happened to re-trigger it.
		exitStatus = "load_pending_failed"
		logger.Warnf(ctx, "wiki ingest: failed to load pending list for KB %s: %v", payload.KnowledgeBaseID, loadErr)
		return fmt.Errorf("wiki ingest: load pending list: %w", loadErr)
	}
	if progress != nil && progress.claimErr != nil {
		defer func() { retErr = errors.Join(retErr, progress.claimErr) }()
	}
	pendingOpsCount = len(pendingOps)
	if len(pendingOps) == 0 {
		exitStatus = "no_pending_ops"
		logger.Infof(ctx, "wiki ingest: no pending operations for KB %s", payload.KnowledgeBaseID)
		// We claimed nothing, but rows may still exist held by a FRESH claim
		// (a concurrent batch that is still running, or one that crashed
		// mid-flight and left claimed_at stamped). This no-op return does not
		// chain a follow-up, so without a safety net a crashed batch's rows
		// would sit unclaimable until wikiClaimStaleAfter AND never get
		// re-triggered afterwards — stranding the KB indefinitely. Schedule a
		// coalesced recheck timed past the stale threshold so those rows are
		// reclaimed automatically once eligible.
		recheckPayload := payload
		recheckPayload.KnowledgeID = ""
		followUpScheduled = s.scheduleStaleClaimRecheck(ctx, recheckPayload)
		return nil
	}

	logger.Infof(ctx, "wiki ingest: batch processing %d ops for KB %s", len(pendingOps), payload.KnowledgeBaseID)
	// The parse attempt each document's op was queued under, for the slot
	// release after reduce (see finalizeWikiSubtask).
	opAttempts := make(map[string]int, len(pendingOps))
	for _, op := range pendingOps {
		if op.Op == WikiOpIngest {
			opAttempts[op.KnowledgeID] = op.Attempt
		}
	}

	// 异常退出时释放本轮领取；持久进度按代次清理，不能释放后来接手的新 worker。
	// 清理使用有界的独立上下文，普通非持久化 Lite 批次没有领取记录。
	claimsSettled := false
	if (s.redisClient != nil || progress != nil || payload.KnowledgeID != "") && len(peekedIDs) > 0 {
		defer func() {
			if claimsSettled {
				return
			}
			releaseCtx, releaseCancel := wikiIngestCleanupContext(ctx)
			defer releaseCancel()
			var releaseErr error
			if progress != nil {
				// Early errors (including plan persistence, publication and handoff)
				// must reach the same terminal path as ordinary page failures.
				releaseErr = errors.Join(progress.retry(releaseCtx, pendingOps), progress.release(releaseCtx))
				retErr = errors.Join(retErr, releaseErr)
			} else {
				releaseErr = s.pendingRepo.ReleaseByIDs(releaseCtx, peekedIDs)
			}
			if err := releaseErr; err != nil {
				logger.Warnf(ctx, "wiki ingest: failed to release %d claims on abnormal exit for KB %s: %v", len(peekedIDs), payload.KnowledgeBaseID, err)
				return
			}
			logger.Warnf(ctx, "wiki ingest: released %d claimed rows on abnormal exit for KB %s (re-claimable immediately)", len(peekedIDs), payload.KnowledgeBaseID)
		}()
	}

	// Keep configuration failures recoverable, including plans already
	// written before an administrator removed the model. Transient lookup
	// errors use the same durable limit as all other interrupted work.
	if modelErr != nil {
		exitStatus = "get_chat_model_failed"
		if !errors.Is(modelErr, ErrModelNotFound) && !isFinalAsynqAttempt(ctx) {
			return fmt.Errorf("wiki ingest: get chat model: %w", modelErr)
		}
		for _, op := range pendingOps {
			progress.stop(op.dbID, "Wiki synthesis model unavailable. Check the knowledge base model settings")
		}
		if err := progress.retry(ctx, pendingOps); err != nil {
			return err
		}
		claimsSettled = true
		payload.KnowledgeID = ""
		followUpScheduled = s.scheduleFollowUp(ctx, payload, wikiFollowUpDelay, batchSize, maxInflight, false)
		return nil
	}

	// Resolve extraction granularity once per batch. Historical rows with
	// empty/unknown values fall back to Standard via Normalize(). Failures
	// to load the KB (unlikely since we're already acting on it) also
	// degrade gracefully to Standard.
	var wikiConfig *types.WikiConfig
	if kb, kbErr := s.kbService.GetKnowledgeBaseByID(ctx, payload.KnowledgeBaseID); kbErr == nil && kb != nil && kb.WikiConfig != nil {
		wikiConfig = kb.WikiConfig
	}

	batchCtx := s.newWikiBatchContext(payload.KnowledgeBaseID, wikiConfig)
	if progress != nil {
		progress.seedIdentities(batchCtx)
	}

	// 1. MAP PHASE (Parallel extraction and generation of updates)
	var mapMu sync.Mutex
	var failedOps []WikiPendingOp
	slugUpdates := make(map[string][]SlugUpdate)
	var docResults []*docIngestResult
	var retractFolderIDs []string
	retractFoldersByKID := make(map[string][]string)
	// rateLimited flips true when any map/reduce LLM failure looks like an
	// upstream 429/quota trip. It steers the follow-up scheduler onto the
	// longer wikiRateLimitBackoff so retries don't keep hammering an already
	// saturated rpm budget. Guarded by mapMu (map phase) / reduceMu (reduce
	// phase) — both are held when written.
	rateLimited := false

	// A slow extract must leave time to prepare, publish and settle its
	// completed siblings. Only Map shares this earlier deadline.
	// Short deliveries need at least as much time for SQL and Reduce as
	// for extraction. On long deliveries reserve at most ten minutes.
	mapWork, finishMap := wikiWorkContext(ctx, 10*time.Minute, 2)
	defer finishMap()
	eg, mapCtx := errgroup.WithContext(mapWork)
	eg.SetLimit(mapParallel) // Map phase limit (configurable via WikiConfig)

	for i, op := range pendingOps {
		op := op
		waves := (len(pendingOps) - i + mapParallel - 1) / mapParallel
		eg.Go(func() error {
			// 计划已落库就复用其规范 slug 和 Map 输出，不重复调用提取模型。
			if progress != nil && progress.restored(op) {
				mapMu.Lock()
				if op.Op == WikiOpRetract {
					retractOps++
					retractHandled++
				} else {
					ingestOps++
					ingestSucceeded++
				}
				mapMu.Unlock()
				return nil
			}
			if op.Op == WikiOpRetract {
				// Resolve the authoritative page set at run-time. The caller
				// (knowledgeService.cleanupWikiOnKnowledgeDelete) captures
				// PageSlugs from a DB snapshot taken *before* this task fires,
				// but there is a window where:
				//   - cleanup ran before ingest → snapshot is empty, but a
				//     concurrent ingest may have already created pages by now
				//   - a previous ingest batch created new pages after cleanup
				//     captured its snapshot
				// Re-querying ListPagesBySourceRef here unions the caller's
				// slugs with whatever currently references the knowledge, so
				// no page is left un-retracted. It also lets us support
				// callers that deliberately enqueue retract with empty
				// PageSlugs as "figure it out yourself" — see
				// cleanupWikiOnKnowledgeDelete's comment (3).
				slugSet := make(map[string]struct{}, len(op.PageSlugs))
				folderSet := make(map[string]struct{}, len(op.FolderIDs))
				for _, slug := range op.PageSlugs {
					if slug == "" {
						continue
					}
					slugSet[slug] = struct{}{}
				}
				for _, folderID := range op.FolderIDs {
					if folderID != "" {
						folderSet[folderID] = struct{}{}
					}
				}
				if op.KnowledgeID != "" {
					livePages, err := s.wikiService.ListPagesBySourceRef(mapCtx, payload.KnowledgeBaseID, op.KnowledgeID)
					if err != nil {
						logger.Warnf(mapCtx, "wiki ingest: retract lookup failed for %s: %v", op.KnowledgeID, err)
						// An incomplete live lookup cannot freeze the delete-time page list.
						mapMu.Lock()
						failedOps = append(failedOps, op)
						mapMu.Unlock()
						return nil
					} else {
						for _, p := range livePages {
							if p == nil || p.Slug == "" {
								continue
							}
							// Index pages never carry real source_refs;
							// if they somehow surface here, skip — the
							// reduce stage would be a no-op anyway.
							if p.PageType == types.WikiPageTypeIndex {
								continue
							}
							slugSet[p.Slug] = struct{}{}
							if p.FolderID != "" {
								folderSet[p.FolderID] = struct{}{}
							}
						}
					}
				}

				mapMu.Lock()
				retractOps++
				retractHandled++
				docPreview = append(docPreview, fmt.Sprintf("retract[%s]: %s (%d slugs)", previewText(op.KnowledgeID, 24), previewText(op.DocTitle, 48), len(slugSet)))

				for slug := range slugSet {
					slugUpdates[slug] = append(slugUpdates[slug], SlugUpdate{
						Slug:              slug,
						Type:              "retract",
						RetractDocContent: op.DocSummary,
						DocTitle:          op.DocTitle,
						KnowledgeID:       op.KnowledgeID,
						Language:          types.ResolveLanguageName(ctx, op.Language),
					})
				}
				for folderID := range folderSet {
					retractFolderIDs = append(retractFolderIDs, folderID)
					retractFoldersByKID[op.KnowledgeID] = append(retractFoldersByKID[op.KnowledgeID], folderID)
				}
				mapMu.Unlock()
				return nil
			}

			// Ingest
			mapMu.Lock()
			ingestOps++
			mapMu.Unlock()

			logger.Infof(mapCtx, "wiki ingest: processing document '%s' (%s)", op.DocTitle, op.KnowledgeID)
			docCtx := mapCtx
			// Reserve a share for documents still waiting on the Map limit.
			if end, ok := mapCtx.Deadline(); ok && waves > 1 {
				var cancel context.CancelFunc
				docCtx, cancel = context.WithTimeout(mapCtx, time.Until(end)/time.Duration(waves))
				defer cancel()
			}
			if progress != nil {
				docCtx = progress.meter(docCtx, progress.claims[op.dbID])
			}
			result, updates, err := s.mapOneDocumentRecovered(docCtx, chatModel, payload, op, batchCtx)
			if err != nil {
				mapMu.Lock()
				if progress != nil {
					progress.stop(op.dbID, wikiStopReason(err))
				}
				ingestFailed++
				failedOps = append(failedOps, op)
				if isLikelyRateLimitError(err) {
					rateLimited = true
				}
				mapMu.Unlock()
				logger.Warnf(mapCtx, "wiki ingest: failed to map knowledge %s: %v", op.KnowledgeID, err)
				return nil // Don't fail the whole batch
			}

			if result != nil {
				mapMu.Lock()
				ingestSucceeded++
				docResults = append(docResults, result)
				docPreview = append(docPreview, fmt.Sprintf("ingest[%s]: title=%s summary=%s", previewText(result.KnowledgeID, 24), previewText(result.DocTitle, 40), previewText(result.Summary, 64)))
				for _, u := range updates {
					slugUpdates[u.Slug] = append(slugUpdates[u.Slug], u)
				}
				mapMu.Unlock()

				// No fail-count reset needed: a successful op is added
				// to peekedIDs and gets DELETEd from task_pending_ops at
				// trim time, so there is no stale fail_count column to
				// scrub. Compare with the legacy Redis path, which kept
				// a separate wiki:failcount:<...> key alive for 24h
				// regardless of whether the original op had drained.
				//
				// The finalizing slot is drained later (after reduce +
				// publish) in the docResults loop, so "completed" only
				// arrives once wiki is fully written.
			} else {
				// err == nil && result == nil: mapOneDocument skipped this
				// doc at a terminal, non-retryable state (knowledge
				// deleted / no chunks / insufficient text). It produces no
				// docResult and is not a failedOp, so neither the success
				// nor the dead-letter drain path will fire. Release the
				// finalizing slot here so the row doesn't hang in
				// "finalizing" until the housekeeping sweep marks it
				// failed. The matching +1 was seeded by
				// KnowledgePostProcess.SetFinalizing.
				if progress == nil {
					s.finalizeWikiSubtask(mapCtx, op.KnowledgeID, op.Attempt)
				}
			}
			return nil
		})
	}
	_ = eg.Wait()
	finishMap()

	// Re-read identity claims after every map worker has chosen a slug so
	// concurrent romanizations of the same title collapse before taxonomy
	// planning and Reduce lock by slug.
	slugUpdates = s.remapSlugUpdatesByIdentity(ctx, payload.KnowledgeBaseID, slugUpdates, batchCtx)

	// Plan the directory once for the whole batch BEFORE reduce. Reduce writes
	// pages in parallel, so it can't converge on shared folders on its own; this
	// single pass assigns every new entity/concept slug a coherent category_path
	// that reuses existing folders. Reduce then only applies the plan to pages
	// that don't already have a category (user-curated pages are never churned).
	taxonomyCtx := ctx
	if progress != nil {
		var contributors []types.WikiProgressClaim
		for _, doc := range docResults {
			contributors = append(contributors, progress.claims[progress.canonical[doc.KnowledgeID].dbID])
		}
		taxonomyCtx = progress.meter(ctx, contributors...)
		progress.stage = "saving the document plan"
	}
	// Directory suggestions are optional. Bound them separately so a stalled
	// planner cannot prevent all completed Map outputs from being committed.
	taxonomyCtx, stopTaxonomy := wikiPhaseContext(taxonomyCtx, 2*time.Minute, 4)
	plan := s.planBatchTaxonomy(taxonomyCtx, chatModel, kb, slugUpdates, lang)
	stopTaxonomy()
	batchCtx.PlannedFolderID = s.resolvePlannedFolders(ctx, kb, plan)

	// 冻结新计划后合并恢复记录；已保存的成功页只补收尾，不再参与 Reduce。
	var resumedPages []string
	if progress != nil {
		var progressErr error
		slugUpdates, docResults, resumedPages, progressErr = progress.prepare(
			ctx, s, pendingOps, failedOps, docResults, slugUpdates, retractFoldersByKID, batchCtx,
		)
		if progressErr != nil {
			failedOps = append(failedOps, progress.prepareFailed...)
			defer func() { retErr = errors.Join(retErr, progressErr) }()
		}
		// Only prepared retracts may contribute folder cleanup or change records.
		retractFolderIDs = nil
		retractHandled = 0
		for _, state := range progress.states {
			if state == nil || state.Plan == nil || state.Plan.Op != WikiOpRetract {
				continue
			}
			plan, decodeErr := decodeWikiDurablePlan(state)
			if decodeErr != nil {
				return decodeErr
			}
			retractHandled++
			retractFolderIDs = append(retractFolderIDs, plan.Folders...)
		}
	}

	var settlementErrors []error
	if progress != nil {
		progress.stage = "page updates or finalization"
		progress.settlement = newWikiDocumentSettlement(progress, s, payload, docResults, slugUpdates)
		// 重启后已完成的文档不必等待同批其他文档再次进入 Reduce。
		if err := progress.settlement.settleReady(settlementCtx); err != nil {
			settlementErrors = append(settlementErrors, err)
			logger.Warnf(ctx, "wiki ingest: preserve ready document for task retry: %v", err)
		}
	}

	// 2. REDUCE PHASE (Parallel upserting grouped by Slug)
	egReduce, reduceCtx := errgroup.WithContext(ctx)
	egReduce.SetLimit(reduceParallel) // Reduce phase limit (LLM + DB concurrent connections, configurable)

	var reduceMu sync.Mutex
	allPagesAffected := append([]string(nil), resumedPages...)
	var ingestPagesAffected []string
	var retractPagesAffected []string
	// failedAdditionSlugs collects entity/concept slugs whose page
	// generation LLM call failed (so the page was never written). The
	// post-reduce cleanup step uses this set to strip dead [[slug]]
	// references from the same batch's summary pages and exclude failed
	// pages from finalize processing.
	failedAdditionSlugs := make(map[string]struct{})
	// unappliedSlugKIDs collects the knowledge_ids that contributed to a
	// slug whose update never landed — either because we could NOT acquire
	// the per-slug lock within wikiSlugLockWait, or because reduce returned
	// an error. In both cases the page keeps its prior content, so the
	// owning document(s) must be re-queued rather than trimmed — otherwise
	// the row is deleted and the contribution is silently lost forever
	// (finalize only rebuilds the index / cross-links, it does not re-run
	// reduce). requeueFailedOps' fail_count budget bounds the retries and
	// dead-letters a document whose slug fails/stays hot permanently.
	unappliedSlugKIDs := make(map[string]struct{})
	// collectUnapplied records every knowledge_id backing a slug we failed
	// to apply. Caller holds no lock; it takes reduceMu itself.
	collectUnapplied := func(updates []SlugUpdate) {
		reduceMu.Lock()
		for _, u := range updates {
			if u.KnowledgeID != "" {
				unappliedSlugKIDs[u.KnowledgeID] = struct{}{}
			}
		}
		reduceMu.Unlock()
	}

	// Build the kid → wikiSpan lookup before kicking off reduce. Each
	// per-slug reduce attaches a postprocess.wiki.page[slug] subspan
	// under the FIRST contributing doc's wiki span — see comment in
	// reduceSlugUpdates for the multi-contributor attribution rule.
	kidToWikiSpan := make(map[string]*Span, len(docResults))
	for _, r := range docResults {
		if r != nil && r.WikiSpan != nil {
			kidToWikiSpan[r.KnowledgeID] = r.WikiSpan
		}
	}

	remaining := len(slugUpdates)
	for slug, updates := range slugUpdates {
		slug := slug
		updates := updates
		waves := (remaining + reduceParallel - 1) / reduceParallel
		remaining--
		egReduce.Go(func() error {
			// A wedged editor must leave an opportunity for queued pages.
			// Keep settlement outside the model and lock deadline.
			pageCtx := reduceCtx
			if waves > 1 {
				var stopPage context.CancelFunc
				pageCtx, stopPage = wikiPhaseContext(reduceCtx, wikiSlugLockRenewMax, min(waves, 4))
				defer stopPage()
			}
			var (
				changed        bool
				affectedType   string
				additionFailed bool
				updateDeferred bool
				reduceErr      error
			)
			// Serialize same-slug read-modify-write across concurrent batches
			// (standard mode). runs fn directly in Lite mode.
			runLocked := func(reduceCtx context.Context) error {
				// errgroup does not recover panics; see mapOneDocumentRecovered.
				defer func() {
					if r := recover(); r != nil {
						logger.Errorf(reduceCtx, "wiki ingest: reduce panicked for slug %s: %v\n%s",
							slug, r, debug.Stack())
						reduceErr = fmt.Errorf("wiki reduce panicked for slug %s: %v", slug, r)
					}
				}()
				reduce := func(callCtx context.Context, pending []SlugUpdate) (bool, string, bool, bool, error) {
					return s.reduceSlugUpdates(
						callCtx, chatModel, payload.KnowledgeBaseID, slug, pending,
						payload.TenantID, batchCtx, kidToWikiSpan,
					)
				}
				if progress != nil {
					changed, affectedType, additionFailed, updateDeferred, reduceErr = progress.reduce(
						reduceCtx, s, slug, updates, reduce,
					)
				} else {
					changed, affectedType, additionFailed, updateDeferred, reduceErr = reduce(reduceCtx, updates)
				}
				// 归并失败统一交给下方分类；不能当成锁失败而丢掉失败记录和恢复机会。
				return nil
			}
			acquired, lockErr := s.withSlugLock(pageCtx, payload.KnowledgeBaseID, slug, runLocked)
			if lockErr != nil {
				collectUnapplied(updates)
				// ctx cancelled (batch timeout / shutdown) — stop quietly.
				return nil
			}
			if !acquired {
				if progress != nil {
					for _, u := range updates {
						progress.busy.Store(progress.canonical[u.KnowledgeID].dbID, true)
					}
				}
				// Contended slug we couldn't get in time. The page keeps its
				// prior content, so the documents that fed this slug are NOT
				// done: record their knowledge_ids so the trim phase re-queues
				// them (via the failed-op retry budget) for a later,
				// hopefully-uncontended batch instead of deleting their rows.
				logger.Warnf(reduceCtx, "wiki ingest: slug %s still busy, deferring update", slug)
				collectUnapplied(updates)
				return nil
			}
			if updateDeferred {
				// The page kept its previous body because the rewrite dropped
				// table rows that are still on it. Not an error and the page is
				// not damaged, but this slug's contribution never landed, so the
				// documents behind it must survive the trim phase and come back
				// in a later batch — trimming them here would delete their
				// pending row and lose the addition for good.
				logger.Warnf(reduceCtx,
					"wiki ingest: slug %s kept its previous content (rewrite dropped rows), deferring update",
					slug)
				collectUnapplied(updates)
			}
			if reduceErr != nil || additionFailed || updateDeferred {
				if progress != nil {
					for _, u := range updates {
						progress.otherFailure.Store(progress.canonical[u.KnowledgeID].dbID, true)
					}
				}
			}
			if reduceErr != nil {
				// The page's read-modify-write failed, so this slug's update
				// never landed. Re-queue the contributing documents (same
				// fail_count budget as a map failure) so a later batch retries
				// instead of silently dropping the row at trim time.
				logger.Warnf(reduceCtx, "wiki ingest: reduce failed for slug %s: %v", slug, reduceErr)
				collectUnapplied(updates)
				if isLikelyRateLimitError(reduceErr) {
					reduceMu.Lock()
					rateLimited = true
					reduceMu.Unlock()
				}
			}
			if changed {
				reduceMu.Lock()
				allPagesAffected = append(allPagesAffected, slug)
				if affectedType == "ingest" {
					ingestPagesAffected = append(ingestPagesAffected, slug)
				} else if affectedType == "retract" {
					retractPagesAffected = append(retractPagesAffected, slug)
				}
				reduceMu.Unlock()
			}
			if additionFailed {
				if progress != nil {
					collectUnapplied(updates)
				}
				reduceMu.Lock()
				failedAdditionSlugs[slug] = struct{}{}
				reduceMu.Unlock()
			}
			if progress != nil && reduceErr == nil && !additionFailed && !updateDeferred {
				// 必须等整组贡献及反链返回后再唤醒文档，避免删除其他 worker 尚在读取的计划。
				if err := progress.settlement.completeSlug(settlementCtx, slug); err != nil {
					reduceMu.Lock()
					settlementErrors = append(settlementErrors, err)
					reduceMu.Unlock()
					logger.Warnf(ctx, "wiki ingest: preserve document after slug %s for task retry: %v", slug, err)
				}
			}
			return nil
		})
	}
	_ = egReduce.Wait()

	tailCtx, tailCancel := wikiIngestCleanupContext(ctx)
	defer tailCancel()

	if progress != nil {
		// 其他文档仍可完成，但本轮发生的发布或结算错误必须返回给任务重试。
		// 不能在批尾自动重试后吞掉错误，否则原本待恢复的回执和计数会被提前消费。
		if err := errors.Join(settlementErrors...); err != nil {
			return fmt.Errorf("wiki ingest: preserve failed document settlement: %w", err)
		}
		if err := progress.settlement.settleReady(tailCtx); err != nil {
			return fmt.Errorf("wiki ingest: settle ready documents: %w", err)
		}
	}

	// Sanitize the doc summary pages produced by this batch BEFORE we
	// rebuild the index. The summary LLM (run during
	// map) was free to inject [[entity/foo|name]] links to every slug it
	// saw extracted, but reduce may have failed to materialize some of
	// those slugs into actual pages. Rewrite those dead links to plain
	// text so the summary doesn't contain unresolvable references.
	// 持久计划中的实体失败仍会续跑，不永久剥掉已成功摘要里的暂未就绪链接。
	if progress == nil && len(failedAdditionSlugs) > 0 && len(docResults) > 0 {
		s.sanitizeDeadSummaryLinks(tailCtx, payload.KnowledgeBaseID, docResults, failedAdditionSlugs, batchCtx)
	}

	var checkpointedPageIDs map[string]string
	if progress != nil {
		var identityErr error
		allPagesAffected, checkpointedPageIDs, identityErr = progress.affectedIdentities(tailCtx, s, allPagesAffected)
		if identityErr != nil {
			return fmt.Errorf("wiki ingest: validate applied identities: %w", identityErr)
		}
	}
	totalPagesAffected = len(allPagesAffected)

	publishSlugs := allPagesAffected
	if progress != nil {
		var identityErr error
		publishSlugs, _, identityErr = progress.unsettledIdentities(tailCtx, s, allPagesAffected)
		if identityErr != nil {
			return fmt.Errorf("wiki ingest: validate pending publication identities: %w", identityErr)
		}
	}

	// Project one bounded summary into the knowledge-base activity feed.
	// Detailed per-document Wiki log rows duplicated that feed and were never
	// consumed by retrieval, so the activity record is now written directly.
	wikiActivityActions := make(map[string]int, 2)
	for _, op := range pendingOps {
		if op.Op == WikiOpRetract {
			wikiActivityActions["retract"]++
		}
	}
	for _, r := range docResults {
		if r != nil {
			wikiActivityActions["ingest"]++
		}
	}
	RecordWikiContentActivity(tailCtx, s.audit, payload.TenantID, payload.KnowledgeBaseID, wikiActivityActions)

	// Publish freshly-generated pages immediately (NOT deferred to finalize):
	// users should see a document's wiki pages as soon as their content is
	// written, not after the debounce window. This is a cheap status flip.
	if len(publishSlugs) > 0 {
		logger.Infof(ctx, "wiki ingest: publishing draft pages")
		var publishErr error
		if progress != nil {
			publishErr = progress.publishUnsettledPages(tailCtx, s, publishSlugs)
		} else {
			publishErr = s.publishDraftPages(tailCtx, payload.KnowledgeBaseID, publishSlugs)
		}
		if publishErr != nil && progress != nil {
			return fmt.Errorf("wiki ingest: publish checkpointed pages: %w", publishErr)
		}
	}

	// Defer KB-global convergence (index-intro rebuild + dead-link cleanup +
	// cross-link injection) to a debounced per-KB wiki:finalize task instead of
	// running it at the tail of every 5-doc batch. We record what changed into
	// the finalize lane and schedule a coalesced trigger; a burst of N documents
	// then rebuilds the index ONCE. See ProcessWikiFinalize.
	//
	// freshTitleBySlug carries the (slug → title) pairs this batch successfully
	// wrote (minus reduce-phase failures) so finalize's cross-link pass can
	// linkify mentions of the new pages.
	freshTitleBySlug := make(map[string]string, len(docResults)*4)
	for _, dr := range docResults {
		if dr == nil {
			continue
		}
		for _, p := range dr.Pages {
			if progress != nil && checkpointedPageIDs[p.Slug] == "" {
				continue
			}
			if p.Slug == "" || p.Title == "" {
				continue
			}
			if _, bad := failedAdditionSlugs[p.Slug]; bad {
				continue
			}
			freshTitleBySlug[p.Slug] = p.Title
		}
	}
	finalizeSlugs := publishSlugs
	if len(finalizeSlugs) > 0 || len(docResults) > 0 || retractHandled > 0 || len(retractFolderIDs) > 0 {
		changes := make([]wikiFinalizeChange, 0, len(docResults)+len(pendingOps))
		for _, r := range docResults {
			if progress != nil && (len(finalizeSlugs) == 0 ||
				progress.settlement.isHandedOff(progress.canonical[r.KnowledgeID].dbID)) {
				continue
			}
			changes = append(changes, wikiFinalizeChange{
				Action: wikiFinalizeAdded, DocTitle: r.DocTitle, DocSummary: r.Summary,
			})
		}
		for _, op := range pendingOps {
			if progress != nil && !progress.restored(op) {
				continue
			}
			if op.Op == WikiOpRetract {
				changes = append(changes, wikiFinalizeChange{
					Action: wikiFinalizeRemoved, DocTitle: op.DocTitle, DocSummary: op.DocSummary,
				})
			}
		}
		if progress != nil {
			if _, finalizeErr := s.enqueueFinalizeRows(
				progress.handoffContext(tailCtx), payload, finalizeSlugs, freshTitleBySlug, changes, retractFolderIDs,
			); finalizeErr != nil {
				exitStatus = "finalize_enqueue_failed"
				failCtx, failCancel := wikiIngestCleanupContext(ctx)
				for _, r := range docResults {
					if r != nil && r.WikiSpan != nil &&
						!progress.settlement.isSettled(progress.canonical[r.KnowledgeID].dbID) {
						s.tracker().FailSpan(
							failCtx, r.WikiSpan, "FINALIZE_ENQUEUE_FAILED", finalizeErr.Error(), finalizeErr,
						)
					}
				}
				failCancel()
				return fmt.Errorf("wiki ingest: persist checkpointed tail: %w", finalizeErr)
			}
		} else {
			var enqueueErr error
			finalizeRowsFailed, enqueueErr = s.enqueueFinalize(
				ctx, payload, finalizeSlugs, freshTitleBySlug, changes, retractFolderIDs)
			if enqueueErr != nil {
				exitStatus = "finalize_enqueue_failed"
				failCtx, failCancel := wikiIngestCleanupContext(ctx)
				for _, r := range docResults {
					if r != nil && r.WikiSpan != nil {
						s.tracker().FailSpan(
							failCtx, r.WikiSpan, "FINALIZE_ENQUEUE_FAILED", enqueueErr.Error(), enqueueErr,
						)
					}
				}
				failCancel()
				// Keep source operations and finalizing slots intact. The claim-release
				// defer and asynq retry can recover work that never became durable.
				return enqueueErr
			}
		}
	}

	// Close postprocess.wiki spans for every successfully-mapped doc.
	// Span duration now spans map + reduce + index rebuild + cleanup +
	// cross-link injection + publish, matching the wall-clock window
	// the user thinks of as "wiki processing for this knowledge".
	// Per-doc page write outcomes are summarised in the output so the
	// trace viewer can show how many of the doc's extracted pages
	// actually landed (vs. dropped because reduce-phase generation
	// failed).
	spanCtx, spanCancel := wikiIngestCleanupContext(ctx)
	for _, r := range docResults {
		if r == nil {
			continue
		}
		if progress != nil && progress.settlement.isSettled(progress.canonical[r.KnowledgeID].dbID) {
			continue
		}
		// A successfully-mapped doc is terminal for its wiki op, so
		// release the knowledge's slot in pending_subtasks_count (the row
		// promotes to completed once the counter hits zero). Done before
		// the WikiSpan nil-check below so a doc that had no attempt to
		// attach a span to still drains its counter slot. The matching +1
		// is seeded by KnowledgePostProcess.SetFinalizing.
		//
		// EXCEPT docs with an unapplied slug (contended lock or reduce
		// error): those are re-queued below, so keep their finalizing slot
		// held — the retry (or the dead-letter drain in requeueFailedOps)
		// releases it once the op reaches a real terminal state.
		if _, unapplied := unappliedSlugKIDs[r.KnowledgeID]; !unapplied && progress == nil {
			s.finalizeWikiSubtask(ctx, r.KnowledgeID, opAttempts[r.KnowledgeID])
		}
		if _, incomplete := unappliedSlugKIDs[r.KnowledgeID]; progress != nil && incomplete {
			if r.WikiSpan != nil {
				reason := "Wiki page updates remain incomplete"
				if stopped, ok := progress.stopped.Load(progress.canonical[r.KnowledgeID].dbID); ok {
					reason = stopped.(string)
				}
				s.tracker().FailSpan(spanCtx, r.WikiSpan, "WIKI_INCOMPLETE", reason, errors.New(reason))
			}
			continue
		}
		s.endWikiDocumentSpan(spanCtx, r, failedAdditionSlugs)
	}
	spanCancel()
	// Failed-map docs already had FailSpan called inside
	// mapOneDocument (the failedOps path returns before reaching
	// docResults). Nothing extra to do here for them.

	// Fold documents with an unapplied slug (contended lock or reduce error)
	// into failedOps so they are neither trimmed nor promoted to completed:
	// requeueFailedOps then runs them through the same fail_count budget
	// (retry now, dead-letter once the slug stays permanently hot/broken) as
	// a map-phase failure. A doc already counted as a map failure is skipped
	// to avoid a double fail_count bump.
	if len(unappliedSlugKIDs) > 0 {
		failedKIDs := make(map[string]struct{}, len(failedOps))
		for _, op := range failedOps {
			failedKIDs[op.KnowledgeID] = struct{}{}
		}
		for _, op := range pendingOps {
			if _, unapplied := unappliedSlugKIDs[op.KnowledgeID]; !unapplied {
				continue
			}
			if _, already := failedKIDs[op.KnowledgeID]; already {
				continue
			}
			failedOps = append(failedOps, op)
			failedKIDs[op.KnowledgeID] = struct{}{}
		}
	}

	// Build the trim set: rows that should be removed from
	// task_pending_ops. We start from the full peekedIDs (every row we
	// pulled, even ones de-duplicated by knowledge_id) and subtract
	// any failed op's dbID — those need to stay in place so the
	// requeueFailedOps path can decide between retry and dead-letter.
	failedIDSet := make(map[int64]struct{}, len(failedOps))
	for _, op := range failedOps {
		if op.dbID != 0 {
			failedIDSet[op.dbID] = struct{}{}
		}
	}
	trimIDs := make([]int64, 0, len(peekedIDs))
	for _, id := range peekedIDs {
		if _, fail := failedIDSet[id]; fail {
			continue
		}
		trimIDs = append(trimIDs, id)
	}
	settleCtx, settleCancel := wikiIngestCleanupContext(ctx)
	var trimErr error
	if progress != nil {
		trimErr = progress.settle(settleCtx, s, trimIDs)
	} else {
		trimErr = s.trimPendingList(settleCtx, trimIDs)
	}

	// Settle successful siblings before making failed work claimable again.
	// Durable attempts were charged before Map, including abnormal exits.
	var requeueErr error
	if len(failedOps) > 0 {
		exitStatus = "incomplete"
		if progress != nil {
			requeueErr = progress.retry(settleCtx, failedOps)
		} else {
			requeueErr = s.requeueFailedOps(settleCtx, payload, failedOps)
		}
	}
	settleCancel()
	if err := errors.Join(trimErr, requeueErr); err != nil {
		exitStatus = "settle_failed"
		return fmt.Errorf("wiki ingest: settle claimed rows: %w", err)
	}
	// All claimed rows have now reached a terminal state (deleted on success,
	// released for retry, or dead-lettered), so disarm the abnormal-exit
	// release net.
	claimsSettled = true

	logger.Infof(ctx, "wiki ingest: batch completed for KB %s, %d ops, %d pages affected", payload.KnowledgeBaseID, len(pendingOps), len(allPagesAffected))

	// Pace the follow-up: on a rate-limit trip, back off so the per-minute
	// window can reset instead of retrying the failed docs immediately.
	followUpDelay := wikiFollowUpDelay
	if progress != nil && progress.lockDeferred {
		followUpDelay = 30 * time.Second
	}
	if rateLimited {
		followUpDelay = wikiRateLimitBackoff
		logger.Warnf(ctx, "wiki ingest: KB %s hit upstream rate limiting, backing off follow-up to %s", payload.KnowledgeBaseID, followUpDelay)
	}
	followCtx, followCancel := wikiIngestCleanupContext(ctx)
	// Follow-up fan-out returns to the ordinary backlog after this selected
	// document has settled; it must not keep re-arming the consumed key.
	payload.KnowledgeID = ""
	followUpScheduled = s.scheduleFollowUp(followCtx, payload, followUpDelay, batchSize, maxInflight, rateLimited)
	followCancel()
	return nil
}

// ProcessWikiFinalize runs the debounced, per-KB KB-global convergence pass:
// index-intro rebuild, dead-link cleanup, and cross-link injection. It drains
// the finalize lane of task_pending_ops (written by ProcessWikiIngest via
// enqueueFinalize) so a burst of documents rebuilds the index ONCE instead of
// once per 5-doc batch.
func (s *wikiIngestService) ProcessWikiFinalize(ctx context.Context, t *asynq.Task) error {
	ctx = context.WithValue(ctx, wikiSkipSourceNotesKey{}, true)
	startedAt := time.Now()
	var payload WikiIngestPayload
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		return fmt.Errorf("wiki finalize: unmarshal payload: %w", err)
	}
	ctx = context.WithValue(ctx, types.TenantIDContextKey, payload.TenantID)
	if payload.Language != "" {
		ctx = context.WithValue(ctx, types.LanguageContextKey, payload.Language)
	}
	if s.pendingRepo == nil {
		return nil
	}

	// Same tenant-liveness guard as the ingest batch: finalize calls the
	// synthesis model to rebuild the index page, and a deleted tenant must
	// never accrue new model requests (#3593). Drop the KB's queue.
	if s.tenantIsDeleted(ctx, payload.TenantID) {
		if err := s.clearDeletedKnowledgeBasePendingOps(ctx, payload.KnowledgeBaseID); err != nil {
			return fmt.Errorf("wiki finalize: clear deleted tenant queue: %w", err)
		}
		return nil
	}

	// Per-KB finalize lock, separate from the ingest active lock so finalize
	// and ingest batches never block each other. Coalescing via asynq.TaskID
	// already keeps at most one finalize pending per KB; this guards the
	// reschedule-overlap window against a concurrent index-page write.
	if s.redisClient != nil {
		key := "wiki:finalize:active:" + payload.KnowledgeBaseID
		acquired, err := s.redisClient.SetNX(ctx, key, "1", wikiFinalizeLockTTL).Result()
		if err != nil {
			// Fail CLOSED: proceeding unlocked would let two finalize runs
			// drain the same PeekBatch rows and double-rebuild the index page
			// (GetPage→modify→UpdatePage lost update). Return an error so
			// asynq retries the (coalesced) finalize once Redis recovers,
			// instead of racing a concurrent finalize.
			logger.Warnf(ctx, "wiki finalize: SetNX failed for KB %s: %v (retrying)", payload.KnowledgeBaseID, err)
			return fmt.Errorf("wiki finalize: acquire lock: %w", err)
		} else if !acquired {
			// Another finalize is running; it will drain the lane and
			// reschedule if rows remain. Safe to no-op.
			return nil
		}
		lockCtx, cancelLock := context.WithCancel(context.Background())
		defer func() {
			cancelLock()
			s.redisClient.Del(context.Background(), key)
		}()
		go func() {
			ticker := time.NewTicker(wikiFinalizeLockRenew)
			defer ticker.Stop()
			for {
				select {
				case <-lockCtx.Done():
					return
				case <-ticker.C:
					s.redisClient.Expire(context.Background(), key, wikiFinalizeLockTTL)
				}
			}
		}()
	} else {
		if _, loaded := s.liteFinalizeLocks.LoadOrStore(payload.KnowledgeBaseID, struct{}{}); loaded {
			return nil
		}
		defer s.liteFinalizeLocks.Delete(payload.KnowledgeBaseID)
	}

	rows, err := s.pendingRepo.PeekBatch(ctx, wikiFinalizeTaskType, wikiTaskScope, payload.KnowledgeBaseID, wikiFinalizeMaxRows)
	if err != nil {
		return fmt.Errorf("wiki finalize: peek: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}

	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, payload.KnowledgeBaseID)
	if errors.Is(err, apprepo.ErrKnowledgeBaseNotFound) || (err == nil && kb == nil) {
		if cleanupErr := s.clearDeletedKnowledgeBasePendingOps(ctx, payload.KnowledgeBaseID); cleanupErr != nil {
			return fmt.Errorf("wiki finalize: clear deleted KB queue: %w", cleanupErr)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("wiki finalize: get KB: %w", err)
	}

	// Manual-only Wiki keeps the page APIs and retrieval available, but it must
	// not apply queued automatic changes after the setting is disabled. Drain
	// the finalize rows without running index rebuild, link cleanup, or folder
	// pruning. A queued finalize task can outlive the configuration update, so
	// checking only at enqueue time would leave those changes in flight.
	if !kb.IsWikiAutoGenerateEnabled() {
		ids := make([]int64, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		drainCtx, drainCancel := wikiIngestCleanupContext(ctx)
		err := s.trimPendingList(drainCtx, ids)
		drainCancel()
		if err != nil {
			return fmt.Errorf("wiki finalize: trim automatic lane: %w", err)
		}
		return nil
	}

	// Aggregate the drained rows into: affected slugs (dedup), fresh cross-link
	// refs, and the index-intro change description.
	ids := make([]int64, 0, len(rows))
	pruneRowIDs := make([]int64, 0)
	affectedSet := make(map[string]struct{}, len(rows))
	var affectedSlugs []string
	var freshRefs []linkRef
	var folderPruneIDs []string
	var changeDesc strings.Builder
	var foldedChanges []wikiFinalizeRow
	for _, r := range rows {
		ids = append(ids, r.ID)
		if r.Op == wikiFinalizeOpFolderPrune {
			pruneRowIDs = append(pruneRowIDs, r.ID)
		}
		if len(r.Payload) == 0 {
			continue
		}
		var row wikiFinalizeRow
		if err := json.Unmarshal(r.Payload, &row); err != nil {
			logger.Warnf(ctx, "wiki finalize: unmarshal row id=%d failed: %v", r.ID, err)
			continue
		}
		if r.Op == wikiFinalizeOpFolderPrune {
			folderPruneIDs = append(folderPruneIDs, row.FolderIDs...)
			continue
		}
		if row.Change != nil {
			// Index prose is best effort. Reserve once before generation so a
			// failed trim or duplicate delivery cannot keep billing the change.
			if r.FailCount > 0 {
				continue
			}
			// A change whose rebuild budget is exhausted is dropped: the
			// synthesis model has failed on every attempt and the finalize
			// lane must converge instead of retrying forever.
			if row.Attempts >= wikiFinalizeIndexRetryBudget {
				continue
			}
			count, err := s.pendingRepo.IncrFailCount(ctx, r.ID)
			if err != nil {
				return fmt.Errorf("wiki finalize: reserve index change: %w", err)
			}
			if count != 1 {
				continue
			}
			if row.Change.Action == wikiFinalizeRemoved {
				fmt.Fprintf(&changeDesc, "<document_removed>\n<title>%s</title>\n<summary>%s</summary>\n</document_removed>\n\n", row.Change.DocTitle, row.Change.DocSummary)
			} else {
				fmt.Fprintf(&changeDesc, "<document_added>\n<title>%s</title>\n<summary>%s</summary>\n</document_added>\n\n", row.Change.DocTitle, row.Change.DocSummary)
			}
			foldedChanges = append(foldedChanges, row)
			continue
		}
		if row.Slug != "" {
			if _, ok := affectedSet[row.Slug]; !ok {
				affectedSet[row.Slug] = struct{}{}
				affectedSlugs = append(affectedSlugs, row.Slug)
			}
			if row.Title != "" {
				freshRefs = append(freshRefs, linkRef{slug: row.Slug, matchText: row.Title})
			}
		}
	}

	synthesisModelID := ""
	if kb.WikiConfig != nil {
		synthesisModelID = kb.WikiConfig.SynthesisModelID
	}
	if synthesisModelID == "" {
		synthesisModelID = kb.SummaryModelID
	}
	if synthesisModelID == "" {
		// No model to rebuild the index with; still run the pure-text passes,
		// then drain. Missing model is a config gap, not a transient error.
		logger.Warnf(ctx, "wiki finalize: no synthesis model for KB %s, skipping index rebuild", payload.KnowledgeBaseID)
	}

	batchCtx := s.newWikiBatchContext(payload.KnowledgeBaseID, kb.WikiConfig)
	lang := types.LanguageNameFromContext(ctx)

	indexRebuilt := false
	if kb.IsWikiAutoGenerateEnabled() && changeDesc.Len() > 0 && synthesisModelID != "" {
		chatModel, mErr := s.modelService.GetChatModel(ctx, synthesisModelID)
		if mErr != nil {
			logger.Warnf(ctx, "wiki finalize: get chat model failed: %v", mErr)
		} else if err := s.rebuildIndexPage(ctx, chatModel, payload, changeDesc.String(), lang,
			batchCtx.ContentInstructions); err != nil {
			logger.Warnf(ctx, "wiki finalize: rebuild index failed: %v", err)
		} else {
			indexRebuilt = true
		}
	}

	// A failed rebuild must not consume the folded changes: re-queue each one
	// with an attempt spent so the lane retries after the model recovers,
	// bounded by wikiFinalizeIndexRetryBudget. This pass still drains the
	// original rows; the copies carry the change forward. A missing synthesis
	// model stays a config gap and keeps draining without retries.
	indexChangesRequeued := 0
	if len(foldedChanges) > 0 && !indexRebuilt && synthesisModelID != "" {
		requeued := make([]*types.TaskPendingOp, 0, len(foldedChanges))
		for _, row := range foldedChanges {
			row.Attempts++
			raw, err := json.Marshal(row)
			if err != nil {
				logger.Warnf(ctx, "wiki finalize: requeue index change failed: %v", err)
				continue
			}
			requeued = append(requeued, &types.TaskPendingOp{
				TenantID: payload.TenantID, TaskType: wikiFinalizeTaskType,
				Scope: wikiTaskScope, ScopeID: payload.KnowledgeBaseID,
				Op: wikiFinalizeOpChange, Payload: raw,
			})
		}
		if len(requeued) > 0 {
			if _, _, err := s.persistFinalizeRows(ctx, requeued); err != nil {
				return fmt.Errorf("wiki finalize: requeue index changes: %w", err)
			}
			indexChangesRequeued = len(requeued)
			s.scheduleFinalizeRetry(ctx, payload)
		}
	}

	if len(affectedSlugs) > 0 {
		s.cleanDeadLinks(ctx, payload.KnowledgeBaseID, affectedSlugs, batchCtx)
		s.injectCrossLinks(ctx, payload.KnowledgeBaseID, affectedSlugs, freshRefs, batchCtx)
	}

	// A retract may leave one or more generated folders empty. Do not prune
	// while any ingest row for this KB is queued or claimed: taxonomy planning
	// creates folders before reduce writes pages, so an apparently-empty folder
	// can still be owned by an in-flight batch. The durable prune rows stay in
	// the finalize lane and are retried after the ingest lane drains.
	pruneDeferred := false
	deletedFolders := 0
	if len(folderPruneIDs) > 0 {
		pending, pErr := s.pendingRepo.PendingCount(ctx, wikiTaskType, wikiTaskScope, payload.KnowledgeBaseID)
		if pErr != nil {
			logger.Warnf(ctx, "wiki finalize: cannot verify ingest drain before folder prune: %v", pErr)
			pruneDeferred = true
		} else if pending > 0 {
			pruneDeferred = true
		} else {
			deleted, pruneErr := s.wikiService.PruneEmptyFolderChains(
				ctx, payload.KnowledgeBaseID, uniqueWikiFolderIDs(folderPruneIDs))
			if pruneErr != nil {
				logger.Warnf(ctx, "wiki finalize: prune empty folders failed: %v", pruneErr)
				pruneDeferred = true
			} else {
				deletedFolders = len(deleted)
			}
		}
	}

	// Drain the processed rows. Index changes from a failed rebuild have
	// already been re-queued as fresh rows, so this pass deletes everything
	// it consumed — the retry rides on the copies, not on stale rows.
	idsToTrim := ids
	if pruneDeferred && len(pruneRowIDs) > 0 {
		deferred := make(map[int64]struct{}, len(pruneRowIDs))
		for _, id := range pruneRowIDs {
			deferred[id] = struct{}{}
		}
		idsToTrim = idsToTrim[:0:0]
		for _, id := range ids {
			if _, keep := deferred[id]; !keep {
				idsToTrim = append(idsToTrim, id)
			}
		}
	}
	drainCtx, drainCancel := wikiIngestCleanupContext(ctx)
	err = s.trimPendingList(drainCtx, idsToTrim)
	drainCancel()
	if err != nil {
		return fmt.Errorf("wiki finalize: trim pending rows: %w", err)
	}

	// If more finalize rows landed while we were working, reschedule so they
	// get their own convergence pass.
	rescheduled := false
	if pruneDeferred {
		s.scheduleFinalizeRetry(ctx, payload)
		rescheduled = true
	}
	if n, cErr := s.pendingRepo.PendingCount(ctx, wikiFinalizeTaskType, wikiTaskScope, payload.KnowledgeBaseID); cErr == nil && n > 0 {
		if !pruneDeferred {
			s.scheduleFinalize(ctx, payload)
		}
		rescheduled = true
	}

	logger.Infof(ctx,
		"wiki finalize: kb=%s rows=%d affected_slugs=%d deleted_folders=%d folder_prune_deferred=%v"+
			" index_rebuilt=%v changes_requeued=%d rescheduled=%v elapsed=%s",
		payload.KnowledgeBaseID, len(rows), len(affectedSlugs), deletedFolders,
		pruneDeferred, indexRebuilt, indexChangesRequeued, rescheduled,
		time.Since(startedAt).Round(time.Millisecond),
	)
	return nil
}

// mapOneDocumentRecovered runs mapOneDocument and turns a panic into a map
// failure. errgroup does not recover panics, so one escaping a map worker
// crashed the process before the batch settled its claims; the op was
// claimed again later, hit the same panic, and its document never left
// "finalizing" (in Lite mode the startup recovery crash-looped the server).
// As a failure it goes through the fail_count budget and, at worst, the
// dead-letter path, which releases the document's slot.
func (s *wikiIngestService) mapOneDocumentRecovered(
	ctx context.Context,
	chatModel chat.Chat,
	payload WikiIngestPayload,
	op WikiPendingOp,
	batchCtx *WikiBatchContext,
) (result *docIngestResult, updates []SlugUpdate, err error) {
	defer func() {
		if r := recover(); r != nil {
			logger.Errorf(ctx, "wiki ingest: map panicked for knowledge %s: %v\n%s", op.KnowledgeID, r, debug.Stack())
			result, updates, err = nil, nil, fmt.Errorf("wiki map panicked: %v", r)
		}
	}()
	ctx, err = withWikiMapSteps(ctx)
	if err != nil {
		return nil, nil, err
	}
	return s.mapOneDocument(ctx, chatModel, payload, op, batchCtx)
}

func (s *wikiIngestService) mapOneDocument(
	ctx context.Context,
	chatModel chat.Chat,
	payload WikiIngestPayload,
	op WikiPendingOp,
	batchCtx *WikiBatchContext,
) (*docIngestResult, []SlugUpdate, error) {
	docStartedAt := time.Now()
	knowledgeID := op.KnowledgeID
	lang := types.ResolveLanguageName(ctx, op.Language)

	// Open a postprocess.wiki subspan under the parent attempt's
	// postprocess stage so the actual per-doc work (LLM extraction +
	// summary + classification) shows up in the trace tree. Returns
	// nil when the parent attempt is gone (no panic on missing
	// lookups — span tracker is best-effort).
	wikiSpan := s.beginWikiSubspan(ctx, knowledgeID, types.JSONMap{
		"language":          lang,
		"knowledge_base_id": payload.KnowledgeBaseID,
	})

	// Guard against the ingest/delete race: if the user deleted the doc while
	// this task was queued (wikiIngestDelay = 30s) or while an earlier stage
	// was in flight, we must NOT proceed to LLM extraction — doing so would
	// create wiki pages whose source_refs point at a ghost knowledge ID,
	// permanently unreachable via wiki_read_source_doc.
	gone, err := s.isKnowledgeGone(ctx, payload.KnowledgeBaseID, knowledgeID)
	if err != nil {
		failCtx, cancel := wikiIngestCleanupContext(ctx)
		defer cancel()
		s.tracker().FailSpan(failCtx, wikiSpan, "KNOWLEDGE_LOOKUP_FAILED", err.Error(), err)
		return nil, nil, err
	}
	if gone {
		logger.Infof(ctx, "wiki ingest: knowledge %s has been deleted, skip map", knowledgeID)
		s.tracker().SkipSpan(ctx, wikiSpan, "knowledge_deleted")
		return nil, nil, nil
	}

	// Text chunks of a scanned PDF are image links. The readable prose lives on
	// image_ocr chunks and is not always copied into image_info, so load those
	// chunks and append the pages that are still missing.
	chunks, err := s.chunkRepo.ListChunksByKnowledgeIDAndTypes(ctx, payload.TenantID, knowledgeID, []types.ChunkType{
		types.ChunkTypeText, types.ChunkTypeImageOCR,
	})
	if err != nil {
		s.tracker().FailSpan(ctx, wikiSpan, "LIST_CHUNKS_FAILED", err.Error(), err)
		return nil, nil, fmt.Errorf("get chunks: %w", err)
	}
	if len(chunks) == 0 {
		logger.Infof(ctx, "wiki ingest: document %s has no chunks, skip", knowledgeID)
		s.tracker().SkipSpan(ctx, wikiSpan, "no_chunks")
		return nil, nil, nil
	}

	content := appendScannedPageText(
		reconstructEnrichedContent(ctx, s.chunkRepo, payload.TenantID, chunks),
		chunks,
	)
	rawRuneCount := utf8.RuneCountInString(content)

	// Refuse to run LLM-based extraction when the document carries no real
	// text — e.g. a scanned PDF whose pages were converted to images but where
	// VLM OCR produced nothing usable. Checked against the full reconstructed
	// text so image-heavy opening pages don't mask later textual pages.
	if !hasSufficientTextContent(content) {
		logger.Warnf(ctx,
			"wiki ingest: doc %s has insufficient text content after stripping image markup (raw_len=%d), skipping LLM extraction",
			knowledgeID, rawRuneCount,
		)
		s.tracker().SkipSpan(ctx, wikiSpan, "insufficient_text_content")
		return nil, nil, nil
	}

	segments := splitWikiContentSegments(content, wikiSegmentBudget(chatModel))
	logger.Infof(ctx, "wiki ingest: doc %s chunks=%d content_len(raw=%d,segments=%d)",
		knowledgeID, len(chunks), rawRuneCount, len(segments))

	docTitle := knowledgeID
	// Derive a missing title from the same enabled sources as citations,
	// including standalone OCR but excluding OCR of disabled parents.
	citationChunks := wikiCitationChunks(chunks)
	if kn, err := s.knowledgeSvc.GetKnowledgeByIDOnly(ctx, knowledgeID); err == nil && kn != nil && kn.Title != "" {
		docTitle = kn.Title
	} else {
		for _, ch := range citationChunks {
			if ch.Content != "" {
				lines := strings.SplitN(ch.Content, "\n", 2)
				if len(lines) > 0 && len(lines[0]) > 0 && len(lines[0]) < 200 {
					docTitle = strings.TrimPrefix(strings.TrimSpace(lines[0]), "# ")
					break
				}
			}
		}
	}

	// Citation source reference. We deliberately use only the knowledge ID
	// (not docTitle, which is typically the upload filename) so the filename
	// does not leak into citation strings that downstream LLM prompts may
	// surface during wiki page editing.
	sourceRef := knowledgeID
	oldPageSlugs := s.getExistingPageSlugsForKnowledge(ctx, payload.KnowledgeBaseID, knowledgeID)

	// Pass 0: lightweight candidate slug extraction (skeleton only).
	// On failure we fall back to the legacy single-shot extractor so the doc
	// still gets ingested, just without chunk-level citations.
	var (
		extractedEntities []extractedItem
		extractedConcepts []extractedItem
		slugItems         map[string]extractedItem
		pass0Failed       bool
	)
	logger.Infof(ctx, "wiki ingest: pass 0 — extracting candidate slugs for %s", knowledgeID)
	extractSpan := s.tracker().BeginSubSpan(ctx, wikiSpan, "postprocess.wiki.extract", types.SpanKindSubSpan, types.JSONMap{
		"content_chars":    rawRuneCount,
		"content_segments": len(segments),
		"old_pages":        len(oldPageSlugs),
	})
	extractedEntities, extractedConcepts, slugItems, err = s.extractCandidateSlugs(
		ctx, chatModel, payload.KnowledgeBaseID, segments, lang, oldPageSlugs, batchCtx,
	)
	if err != nil {
		if errors.Is(err, errWikiModelStopped) || errors.Is(err, errWikiModelWindow) ||
			wikiStepFenced(ctx, err) {
			cleanup, stop := wikiIngestCleanupContext(ctx)
			defer stop()
			s.tracker().FailSpan(cleanup, extractSpan, "EXTRACT_FAILED", err.Error(), err)
			s.tracker().FailSpan(cleanup, wikiSpan, "EXTRACT_FAILED", err.Error(), err)
			return nil, nil, err
		}
		logger.Warnf(ctx, "wiki ingest: pass 0 failed for %s (%v) — falling back to legacy extractor", knowledgeID, err)
		pass0Failed = true
		extractedEntities, extractedConcepts, slugItems, err = s.extractEntitiesAndConceptsNoUpsert(
			ctx, chatModel, payload.KnowledgeBaseID, segments, lang, oldPageSlugs, batchCtx,
		)
		if err != nil {
			logger.Warnf(ctx, "wiki ingest: legacy fallback also failed for %s: %v", knowledgeID, err)
			cleanup, stop := wikiIngestCleanupContext(ctx)
			defer stop()
			s.tracker().FailSpan(cleanup, extractSpan, "EXTRACT_FAILED", err.Error(), err)
			s.tracker().FailSpan(cleanup, wikiSpan, "EXTRACT_FAILED", err.Error(), err)
			return nil, nil, err
		}
	}
	s.tracker().EndSpan(ctx, extractSpan, types.JSONMap{
		"entities":         len(extractedEntities),
		"concepts":         len(extractedConcepts),
		"pass0_fallback":   pass0Failed,
		"entities_preview": previewExtractedItems(extractedEntities, 8),
		"concepts_preview": previewExtractedItems(extractedConcepts, 8),
	})

	// Build a deterministically ordered slug listing for Summary's wiki-link
	// input so multi-segment summary prompts share a byte-identical prefix.
	var summaryExtractedPages []string
	for slug := range slugItems {
		summaryExtractedPages = append(summaryExtractedPages, slug)
	}
	sort.Strings(summaryExtractedPages)
	// Wiki summary slug is derived from the knowledge ID rather than the
	// docTitle (which is typically the upload filename). Filename-based slugs
	// like "summary/mx5280-pdf" expose the filename in cross-link contexts
	// that downstream LLM prompts read; a UUID-based slug is uglier but
	// hallucination-safe.
	summarySlug := fmt.Sprintf("summary/%s", slugify(knowledgeID))
	var slugListing string
	for _, slug := range summaryExtractedPages {
		if item, ok := slugItems[slug]; ok {
			aliases := ""
			if len(item.Aliases) > 0 {
				aliases = fmt.Sprintf(" (Aliases: %s)", strings.Join(item.Aliases, ", "))
			}
			slugListing += fmt.Sprintf("- [[%s]] = %s%s\n", slug, item.Name, aliases)
		} else {
			slugListing += fmt.Sprintf("- [[%s]]\n", slug)
		}
	}

	// Summary and chunk classification are independent given Pass 0 output —
	// run them in parallel. Summary handles wiki-link injection; classification
	// attaches concrete chunk IDs to each candidate slug.
	var (
		summaryContent     string
		summaryMergeRounds int
		summaryErr         error
		citations          map[string][]string
		newSlugs           []newSlugFromCitation
		batchCount         int
	)

	// Both calls run in parallel goroutines under the same wikiSpan
	// parent — their subspans will visually overlap in the trace view,
	// which correctly reflects their wall-clock concurrency.
	summarySpan := s.tracker().BeginSubSpan(ctx, wikiSpan, "postprocess.wiki.summary", types.SpanKindSubSpan, types.JSONMap{
		"content_chars":    rawRuneCount,
		"content_segments": len(segments),
		"extracted_slugs":  len(summaryExtractedPages),
	})
	var classifySpan *Span
	if !pass0Failed {
		classifySpan = s.tracker().BeginSubSpan(ctx, wikiSpan, "postprocess.wiki.classify", types.SpanKindSubSpan, types.JSONMap{
			"chunks":     len(chunks),
			"candidates": len(extractedEntities) + len(extractedConcepts),
		})
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		summaryContent, summaryMergeRounds, summaryErr = s.generateDocumentSummary(
			ctx, chatModel, segments, lang, slugListing, batchCtx,
		)
		if summaryErr != nil {
			cleanup, stop := wikiIngestCleanupContext(ctx)
			defer stop()
			s.tracker().FailSpan(cleanup, summarySpan, "SUMMARY_FAILED", summaryErr.Error(), summaryErr)
		} else {
			sumLine, sumBody := splitSummaryLine(summaryContent)
			s.tracker().EndSpan(ctx, summarySpan, types.JSONMap{
				"chars":        utf8.RuneCountInString(summaryContent),
				"segments":     len(segments),
				"merge_rounds": summaryMergeRounds,
				"summary_line": previewText(sumLine, 160),
				"body_preview": previewText(sumBody, 320),
			})
		}
	}()
	go func() {
		defer wg.Done()
		// Skip citation pass when Pass 0 has fallen back to the legacy path —
		// the legacy output already contains paraphrased Details, so chunk
		// citations would be redundant and we'd spend LLM calls for nothing.
		if pass0Failed {
			citations = map[string][]string{}
			return
		}
		candidatesXML := renderCandidateSlugsXML(extractedEntities, extractedConcepts)
		citations, newSlugs, batchCount = s.classifyChunkCitations(
			ctx, chatModel, candidatesXML, citationChunks, lang, batchCtx,
		)
		if err := ctx.Err(); err != nil {
			cleanup, stop := wikiIngestCleanupContext(ctx)
			defer stop()
			s.tracker().FailSpan(cleanup, classifySpan, "CLASSIFY_INTERRUPTED", err.Error(), err)
			return
		}
		s.tracker().EndSpan(ctx, classifySpan, types.JSONMap{
			"cited_slugs":      len(citations),
			"new_slugs":        len(newSlugs),
			"batches":          batchCount,
			"top_cited":        topCitedSlugs(citations, 8),
			"new_slugs_sample": previewNewSlugs(newSlugs, 8),
		})
	}()
	wg.Wait()
	// Citation classification is best effort on provider errors. A cancelled
	// batch, however, must never freeze a partial set of citations as final.
	if err := ctx.Err(); err != nil {
		cleanup, cancel := wikiIngestCleanupContext(ctx)
		defer cancel()
		s.tracker().FailSpan(cleanup, wikiSpan, "MAP_INTERRUPTED", err.Error(), err)
		return nil, nil, err
	}

	// Merge citations back into the item structs (non-failing; items without
	// citations simply keep their Description+Details fallback).
	var uncited int
	extractedEntities, extractedConcepts, uncited = mergeCitationsIntoItems(extractedEntities, extractedConcepts, citations, newSlugs)
	extractedEntities, extractedConcepts = s.reclaimExtractedIdentities(
		ctx, payload.KnowledgeBaseID, extractedEntities, extractedConcepts, batchCtx,
	)

	// Rebuild slugItems so stale entries (for slugs that did not survive the
	// merge) and brand-new slugs discovered by the citation pass are both
	// reflected in summaryExtractedPages tracking.
	slugItems = make(map[string]extractedItem, len(extractedEntities)+len(extractedConcepts))
	for _, item := range extractedEntities {
		if item.Slug != "" {
			slugItems[item.Slug] = item
		}
	}
	for _, item := range extractedConcepts {
		if item.Slug != "" {
			slugItems[item.Slug] = item
		}
	}

	// Reserve one slot for the required document summary. Choose the same
	// slugs for identical candidates regardless of model or map iteration order.
	if limit := batchCtx.MaxPagesPerIngest; limit > 0 && len(slugItems) >= limit {
		slugs := make([]string, 0, len(slugItems))
		for slug := range slugItems {
			slugs = append(slugs, slug)
		}
		sort.Strings(slugs)
		omitted := slugs[limit-1:]
		liveTitles := batchCtx.SlugTitleMany(ctx, omitted)
		summaryContent, _ = rewriteMarkdownWikiLinks(summaryContent, func(link markdownWikiLink) string {
			_, skipped := slices.BinarySearch(omitted, link.slug)
			if !skipped || liveTitles[link.slug] != "" {
				return summaryContent[link.start:link.end]
			}
			if link.display != "" {
				return link.display
			}
			if title := slugItems[link.slug].Name; title != "" {
				return title
			}
			return link.slug
		})
		for _, slug := range omitted {
			delete(slugItems, slug)
		}
	}

	// extractedPages records every wiki page this document materialized
	// (entities, concepts, plus the summary page appended below). The
	// slug is used for link/retract bookkeeping; the title is retained for
	// trace output and finalize processing.
	extractedPages := make([]wikiIngestPageRef, 0, len(slugItems)+1)
	for slug, item := range slugItems {
		if item.Name != "" {
			extractedPages = append(extractedPages, wikiIngestPageRef{Slug: slug, Title: item.Name})
		}
	}

	// Count total distinct chunks cited across all slugs for logging.
	citedChunkSet := make(map[string]bool)
	for _, ids := range citations {
		for _, id := range ids {
			citedChunkSet[id] = true
		}
	}

	var updates []SlugUpdate
	// docSummaryLine is the one-sentence headline used for terse log/audit
	// previews and for <document_added> blocks in retract prompts.
	// docSummary is the full summary body attached to each entity/concept
	// update so the editor model gets rich framing in <source_context>.
	var docSummaryLine string
	var docSummary string

	if summaryErr != nil {
		// Summary is the headline artifact of an ingested document — a
		// document with no summary page is half-ingested and leaves the
		// entity/concept updates hanging without a root to link back to
		// from the index. Historically we just logged and moved on,
		// which meant a single transient 504 permanently dropped the
		// summary page for that document.
		//
		// A provider failure has already spent its request budget.
		logger.Errorf(ctx, "wiki ingest: generate summary failed for %s: %v", knowledgeID, summaryErr)
		s.tracker().FailSpan(ctx, wikiSpan, "SUMMARY_FAILED", summaryErr.Error(), summaryErr)
		return nil, nil, fmt.Errorf("generate summary: %w", summaryErr)
	}
	sumLine, sumBody := splitSummaryLine(summaryContent)
	if sumBody == "" {
		sumBody = summaryContent
	}
	if sumLine == "" {
		sumLine = docTitle
	}
	docSummaryLine = sumLine
	docSummary = sumBody
	if strings.TrimSpace(docSummary) == "" {
		docSummary = sumLine
	}
	updates = append(updates, SlugUpdate{
		Slug:        summarySlug,
		Type:        types.WikiPageTypeSummary,
		DocTitle:    docTitle,
		KnowledgeID: knowledgeID,
		SourceRef:   sourceRef,
		Language:    lang,
		SummaryLine: sumLine,
		SummaryBody: sumBody,
	})
	extractedPages = append(extractedPages, wikiIngestPageRef{Slug: summarySlug, Title: docTitle})

	// Entities
	for _, item := range extractedEntities {
		if _, selected := slugItems[item.Slug]; selected {
			updates = append(updates, SlugUpdate{
				Slug:         item.Slug,
				Type:         types.WikiPageTypeEntity,
				Item:         item,
				DocTitle:     docTitle,
				KnowledgeID:  knowledgeID,
				SourceRef:    sourceRef,
				Language:     lang,
				SourceChunks: item.SourceChunks,
				DocSummary:   docSummary,
			})
		}
	}

	// Concepts
	for _, item := range extractedConcepts {
		if _, selected := slugItems[item.Slug]; selected {
			updates = append(updates, SlugUpdate{
				Slug:         item.Slug,
				Type:         types.WikiPageTypeConcept,
				Item:         item,
				DocTitle:     docTitle,
				KnowledgeID:  knowledgeID,
				SourceRef:    sourceRef,
				Language:     lang,
				SourceChunks: item.SourceChunks,
				DocSummary:   docSummary,
			})
		}
	}

	// Reconcile old page set against new extraction.
	//
	// Three cases:
	//
	//  (a) oldSlug ∉ new → preserve the page and its source refs. Extraction
	//      can omit previously produced slugs even when the document still
	//      supports them. Only actual document deletion should remove their
	//      source refs; cleanupWikiOnKnowledgeDelete handles that path.
	//
	//  (b) oldSlug ∈ new AND slug is an entity/concept page  → reparse
	//      swap: emit BOTH a "retract" (carrying the doc's PRIOR summary
	//      body as the old-version signal) AND the normal addition. The
	//      reduce stage sees HasAdditions=1 + HasRetractions=1 and the
	//      WikiPageModifyUserPrompt correctly tells the editor model to
	//      remove the old K section and add the new K section in one
	//      pass — giving us replace-not-append semantics that "append
	//      new K on top of old K" would otherwise violate.
	//
	//  (c) oldSlug ∈ new AND slug is a summary page (summary/...) →
	//      nothing to do here. reduceSlugUpdates' summary branch
	//      unconditionally overwrites the whole page from the new
	//      SummaryBody, so emitting an extra retract would just be
	//      dead weight that the summary branch discards anyway.
	//
	// priorContribution is the doc's LAST summary body, fetched lazily
	// at this point (rather than pre-loaded into the batch context).
	// Empty on first-ever ingest — in that case oldPageSlugs is also
	// empty, so we never consult it.
	priorContribution := batchCtx.SummaryContentByKnowledgeID(ctx, knowledgeID)

	newSlugSet := make(map[string]bool, len(extractedPages))
	for _, ns := range extractedPages {
		newSlugSet[ns.Slug] = true
	}

	var reparseOverlap, preservedCount int
	for oldSlug := range oldPageSlugs {
		if newSlugSet[oldSlug] {
			// Skip summary slugs — they're overwritten wholesale by the
			// summary update, retract would be ignored downstream.
			if strings.HasPrefix(oldSlug, "summary/") {
				continue
			}
			reparseOverlap++
			updates = append(updates, SlugUpdate{
				Slug:              oldSlug,
				Type:              "retract",
				RetractDocContent: priorContribution,
				DocTitle:          docTitle,
				KnowledgeID:       knowledgeID,
				Language:          lang,
			})
			continue
		}
		preservedCount++
	}

	logger.Infof(ctx,
		"wiki ingest: mapped knowledge %s title=%q candidates=%d chunks=%d batches=%d "+
			"cited_chunks=%d uncited_slugs=%d new_slugs=%d updates=%d reparse_slugs=%d "+
			"preserved_slugs=%d pass0_fallback=%v elapsed=%s",
		knowledgeID, previewText(docTitle, 80),
		len(slugItems), len(chunks), batchCount, len(citedChunkSet), uncited, len(newSlugs),
		len(updates), reparseOverlap, preservedCount, pass0Failed,
		time.Since(docStartedAt).Round(time.Millisecond),
	)

	// Map-phase metrics get attached to the postprocess.wiki span's
	// output, but we do NOT EndSpan here — the batch driver keeps the
	// span open through reduce + index rebuild + cross-link injection
	// + page publish, then closes it once this doc's pages have all
	// been written. That way the span's duration reflects the full
	// "wiki processing for this knowledge" time the user sees in the
	// trace viewer, not just the LLM extraction slice.
	mapStats := types.JSONMap{
		"doc_title":            previewText(docTitle, 120),
		"chunks":               len(chunks),
		"content_raw_chars":    rawRuneCount,
		"content_segments":     len(segments),
		"summary_merge_rounds": summaryMergeRounds,
		"candidate_slugs":      len(slugItems),
		"cited_chunks":         len(citedChunkSet),
		"uncited_slugs":        uncited,
		"new_slugs":            len(newSlugs),
		"updates":              len(updates),
		"reparse_slugs":        reparseOverlap,
		"preserved_slugs":      preservedCount,
		"extracted_pages":      len(extractedPages),
		"summary_chars":        utf8.RuneCountInString(docSummary),
		"pass0_fallback":       pass0Failed,
		"classify_batches":     batchCount,
		"summary_preview":      previewText(docSummaryLine, 160),
	}

	return &docIngestResult{
		KnowledgeID: knowledgeID,
		DocTitle:    docTitle,
		Summary:     docSummaryLine,
		Pages:       extractedPages,
		MapStats:    mapStats,
		WikiSpan:    wikiSpan,
	}, updates, nil
}

func (s *wikiIngestService) extractEntitiesAndConceptsNoUpsert(
	ctx context.Context,
	chatModel chat.Chat,
	kbID string,
	segments []string,
	lang string,
	oldPageSlugs map[string]bool,
	batchCtx *WikiBatchContext,
) ([]extractedItem, []extractedItem, map[string]extractedItem, error) {
	prevSlugsText := formatPreviousSlugs(oldPageSlugs)
	extractionInstructions := ""
	if batchCtx != nil {
		extractionInstructions = batchCtx.ExtractionInstructions
	}

	entities, concepts, err := s.extractCombinedAcrossSegments(
		ctx, segments, oldPageSlugs, true,
		func(callCtx context.Context, segContent string) (string, error) {
			raw, callErr := s.generateWithTemplate(
				callCtx, chatModel, agent.WikiKnowledgeExtractPrompt,
				map[string]string{
					"Content":            segContent,
					"Language":           lang,
					"PreviousSlugs":      prevSlugsText,
					"CustomInstructions": extractionInstructions,
					"InstructionScope":   "wiki_extraction",
				},
			)
			if callErr != nil {
				return "", fmt.Errorf("combined extraction failed: %w", callErr)
			}
			return raw, nil
		},
		nil,
	)
	if err != nil {
		return nil, nil, nil, err
	}

	// Dedup pre-filter is dispatched against the wiki page repo via
	// pg_trgm (see deduplicateExtractedBatch). Until the trgm path
	// lands the dedup pre-filter degrades to "no dedup" which is the
	// safe default — the LLM merge call simply doesn't get a candidate
	// list and the items pass through unchanged.
	entities, concepts = s.deduplicateExtractedBatch(
		ctx, chatModel, kbID, entities, concepts, batchCtx,
	)

	slugItems := make(map[string]extractedItem, len(entities)+len(concepts))
	for _, item := range entities {
		if item.Slug != "" && item.Name != "" {
			slugItems[item.Slug] = item
		}
	}
	for _, item := range concepts {
		if item.Slug != "" && item.Name != "" {
			slugItems[item.Slug] = item
		}
	}

	return entities, concepts, slugItems, nil
}

// resolveSlugUpdateLanguage picks the language the editor prompt should write
// the page in.
//
// A single page aggregates updates from every document that cites it, and an
// update queued before the language field existed — or enqueued from a
// background path that never saw the HTTP language middleware — carries none.
// Scanning for the first update that resolved a language, rather than indexing
// into one bucket, keeps the page localised as long as ANY contributor knew the
// language; the deployment default covers the case where none did. Without the
// fallback the prompt renders "Write in ." and the model picks a language at
// random, which is how single pages ended up in the wrong language.
func resolveSlugUpdateLanguage(ctx context.Context, updates []SlugUpdate) string {
	for _, u := range updates {
		if u.Language != "" {
			return u.Language
		}
	}
	return types.LanguageNameFromContext(ctx)
}

// reduceSlugUpdates returns:
//   - changed:          whether the wiki page was created or updated
//   - affectedType:     "ingest" or "retract" — drives downstream bookkeeping
//   - additionFailed:   true iff the slug had entity/concept additions queued
//     AND the WikiPageModifyUserPrompt LLM call failed, so no page exists/was
//     refreshed for it. Callers use this to sanitize dead [[slug]] links
//     elsewhere (e.g. in the doc's summary page) and to drop the slug from
//     the wiki log feed so users don't see a clickable entry that 404s.
//   - updateDeferred:   true iff the page write was refused by the row guard
//     (ErrWikiWriteDroppedTableRows): the page kept its previous body, so this
//     slug's contribution never landed and its documents must be re-queued
//     rather than trimmed. Distinct from err: a successful write that changes
//     nothing user-visible also leaves `version` alone, and that one IS applied.
//   - err:              transport / repo error from the persisted upsert.
func (s *wikiIngestService) reduceSlugUpdates(
	ctx context.Context,
	chatModel chat.Chat,
	kbID string,
	slug string,
	updates []SlugUpdate,
	tenantID uint64,
	batchCtx *WikiBatchContext,
	kidToWikiSpan map[string]*Span,
) (changed bool, affectedType string, additionFailed bool, updateDeferred bool, err error) {
	// Final safety net for the ingest/delete race: between Map (which already
	// checks isKnowledgeGone) and Reduce there is a long LLM call where the
	// source document may be deleted. Drop any addition/summary updates whose
	// knowledge no longer exists so we don't resurrect a ghost source_ref.
	// Retract updates are kept — they actively remove refs, which is what we
	// want when the doc is gone.
	liveUpdates, err := s.filterLiveUpdates(ctx, kbID, updates)
	if err != nil {
		return false, "", false, false, err
	}
	// 持久回执绑定的是原始贡献集合；过滤后不能用剩余贡献完成全部回执，
	// 也不能把全过滤误记为成功 no-op，须保留原任务供后续恢复。
	if types.WikiPageProgressCommitFromContext(ctx) != nil && len(liveUpdates) != len(updates) {
		return false, "", false, false, errors.New("wiki page progress sources changed before reduce")
	}
	updates = liveUpdates
	if len(updates) == 0 {
		return false, "", false, false, nil
	}

	// Per-slug page span attribution: a single slug can receive
	// contributions from multiple docs in the same batch (entity /
	// concept pages aggregate across sources). We attach the
	// postprocess.wiki.page[slug] subspan under whichever
	// contributing doc's wikiSpan is encountered first in the updates
	// list — span tree topology only allows one parent. Every
	// contributing knowledge id is recorded in the span's `contributors`
	// output so users can still see the full attribution. Pages whose
	// only contributors had no wikiSpan (e.g. their parse attempt
	// already closed and was archived) simply get a nil pageSpan,
	// which the tracker helpers no-op on.
	var (
		pageSpan     *Span
		contributors []string
	)
	{
		seen := make(map[string]bool, len(updates))
		for _, u := range updates {
			kid := u.KnowledgeID
			if kid == "" || seen[kid] {
				continue
			}
			seen[kid] = true
			contributors = append(contributors, kid)
			if pageSpan == nil {
				if sp, ok := kidToWikiSpan[kid]; ok && sp != nil {
					pageSpan = s.tracker().BeginSubSpan(ctx, sp, fmt.Sprintf("postprocess.wiki.page[%s]", slug), types.SpanKindSubSpan, types.JSONMap{
						"slug":         slug,
						"updates":      len(updates),
						"contributors": contributors,
					})
				}
			}
		}
	}
	var page *types.WikiPage
	// Deferred output captures `&page` so it observes the post-merge
	// state (title, page type, content snippet) at function return —
	// that's what's actually useful in the trace viewer, not the
	// stale pre-reduce shell that exists when the defer is registered.
	defer func() {
		if pageSpan == nil {
			return
		}
		// 取消后仍以有界清理上下文记录终态，避免页面 span 留在 running。
		spanCtx, spanCancel := wikiIngestCleanupContext(ctx)
		defer spanCancel()
		if err != nil {
			s.tracker().FailSpan(spanCtx, pageSpan, "REDUCE_FAILED", err.Error(), err)
			return
		}
		if !changed {
			s.tracker().SkipSpan(spanCtx, pageSpan, "no_change")
			return
		}
		out := types.JSONMap{
			"affected_type":   affectedType,
			"addition_failed": additionFailed,
			"contributors":    contributors,
		}
		if page != nil {
			out["page_title"] = previewText(page.Title, 160)
			out["page_type"] = string(page.PageType)
			out["page_summary"] = previewText(page.Summary, 200)
			out["content_preview"] = previewText(page.Content, 320)
			out["source_refs"] = len(page.SourceRefs)
			out["chunk_refs"] = len(page.ChunkRefs)
			out["aliases"] = []string(page.Aliases)
		}
		s.tracker().EndSpan(spanCtx, pageSpan, out)
	}()

	for attempt := 1; ; attempt++ {
		if ctx.Err() != nil {
			return false, "", false, false, ctx.Err()
		}
		if attempt > 1 {
			// 重试重新读取来源存活状态；不重新执行整篇 Map。
			liveUpdates, err = s.filterLiveUpdates(ctx, kbID, updates)
			if err != nil {
				return false, "", false, false, err
			}
			// 重试仍绑定原回执的贡献集合，过滤后不能结算被移除的来源。
			if types.WikiPageProgressCommitFromContext(ctx) != nil && len(liveUpdates) != len(updates) {
				return false, "", false, false, errWikiPageSourceChanged
			}
			updates = liveUpdates
			if len(updates) == 0 {
				return false, "", false, false, nil
			}
			batchCtx = s.wikiPageRetryContext(kbID, batchCtx)
		}
		commit := types.WikiPageProgressCommitFromContext(ctx)
		correcting, _ := ctx.Value(wikiCorrectionKey{}).(bool)
		if meter, ok := ctx.Value(wikiMeterKey{}).(wikiMeter); ok && commit != nil {
			reserveErr := meter.batch.repo.ReserveWikiPage(ctx, *commit, wikiPageConflictMaxAttempts, correcting)
			if reserveErr != nil {
				return false, "", false, false, reserveErr
			}
		}
		changed, affectedType, additionFailed, updateDeferred, err = s.reduceSlugUpdatesOnce(
			ctx, chatModel, kbID, slug, updates, tenantID, batchCtx, &page)
		if commit != nil && (updateDeferred || errors.Is(err, errWikiRewriteQuality)) &&
			!correcting && attempt < wikiPageConflictMaxAttempts {
			ctx = context.WithValue(ctx, wikiCorrectionKey{}, true)
			continue
		}
		if !errors.Is(err, apprepo.ErrWikiPageConflict) || attempt >= wikiPageConflictMaxAttempts {
			// 未落库的生成结果不能记入成功页面集合。
			if err != nil {
				changed = false
			}
			return changed, affectedType, additionFailed, updateDeferred, err
		}
		logger.Debugf(ctx, "wiki ingest: retrying conflicted page %s (attempt %d/%d)",
			slug, attempt+1, wikiPageConflictMaxAttempts)
		if waitErr := waitWikiPageConflictRetry(ctx, attempt); waitErr != nil {
			return false, "", false, false, waitErr
		}
	}
}

// reduceSlugUpdatesOnce 只计算当前页；保存必须仍对应本次读取的快照。
// pageResult 供外层唯一的页面 span 记录最终结果，不承载跨尝试的可变状态。
func (s *wikiIngestService) reduceSlugUpdatesOnce(
	ctx context.Context, chatModel chat.Chat, kbID, slug string, updates []SlugUpdate,
	tenantID uint64, batchCtx *WikiBatchContext, pageResult **types.WikiPage,
) (changed bool, affectedType string, additionFailed bool, updateDeferred bool, err error) {
	readCtx := context.WithValue(ctx, wikiPageRawReadKey{}, true)
	page, err := s.wikiService.GetPageBySlug(readCtx, kbID, slug)
	if ctx.Err() != nil {
		return false, "", false, false, ctx.Err()
	}
	// 持久化路径不能把读取失败当成新页，否则会保存错误的完成回执。
	if types.WikiPageProgressCommitFromContext(ctx) != nil &&
		err != nil && !errors.Is(err, apprepo.ErrWikiPageNotFound) {
		return false, "", false, false, err
	}
	exists := (err == nil && page != nil)

	if !exists {
		hasAdditions := false
		for _, u := range updates {
			if u.Type == types.WikiPageTypeEntity || u.Type == types.WikiPageTypeConcept || u.Type == "summary" {
				hasAdditions = true
				break
			}
		}
		if !hasAdditions {
			return false, "", false, false, nil
		}

		page = &types.WikiPage{
			ID:              uuid.New().String(),
			TenantID:        tenantID,
			KnowledgeBaseID: kbID,
			Slug:            slug,
			Status:          types.WikiPageStatusDraft,
			SourceRefs:      types.StringArray{},
			Aliases:         types.StringArray{},
		}
		// Reset err: GetPageBySlug returned "not found" which we just
		// handled by synthesizing the page. Don't leak that error to
		// the named return — subsequent assignments would mask it
		// anyway, but be explicit.
		err = nil
	}

	*pageResult = page
	if exists {
		// 模型生成期间不持锁，真正写入时由仓储再次原子核对。
		ctx = types.WithWikiPageWriteSnapshot(ctx, page)
	}

	affectedType = "ingest"

	var summaryUpdate *SlugUpdate
	var retracts []SlugUpdate
	var additions []SlugUpdate

	for i, u := range updates {
		if u.Type == "summary" {
			summaryUpdate = &updates[i]
		} else if u.Type == "retract" || u.Type == "retractStale" {
			retracts = append(retracts, u)
			affectedType = "retract"
		} else if u.Type == types.WikiPageTypeEntity || u.Type == types.WikiPageTypeConcept {
			additions = append(additions, u)
			affectedType = "ingest" // Additions override retracts type
		}
	}

	if summaryUpdate != nil {
		page.Title = summaryUpdate.DocTitle + " - Summary"
		body, line := summaryUpdate.SummaryBody, summaryUpdate.SummaryLine
		if correcting, _ := ctx.Value(wikiCorrectionKey{}).(bool); exists && correcting {
			// The frozen candidate already failed the row guard. Reconcile it
			// with the current snapshot instead of replaying the same write.
			instructions := ""
			var titles map[string]string
			slugSet := make(map[string]struct{}, len(page.OutLinks))
			var slugList []string
			addSlug := func(target string) {
				if target == "" {
					return
				}
				if _, ok := slugSet[target]; !ok {
					slugSet[target] = struct{}{}
					slugList = append(slugList, target)
				}
			}
			for _, outSlug := range page.OutLinks {
				addSlug(outSlug)
			}
			for _, outSlug := range wikiOutLinks(body) {
				addSlug(outSlug)
			}
			if batchCtx != nil {
				instructions = batchCtx.ContentInstructions
				if len(slugList) > 0 {
					titles = batchCtx.SlugTitleMany(ctx, slugList)
				}
			}
			slugHandles := newWikiSlugHandles()
			var relatedSlugs strings.Builder
			for _, outSlug := range slugList {
				handle := slugHandles.handle(outSlug)
				title := titles[outSlug]
				if title == "" {
					title = outSlug
				}
				fmt.Fprintf(&relatedSlugs, "- %s (%s)\n", handle, title)
			}
			existingContent := slugHandles.encodeContent(stripWikiInlineChunkCitations(page.Content), slugSet)
			newContent := slugHandles.encodeContent(stripWikiInlineChunkCitations(body), slugSet)
			inputs := map[string]string{
				"PageSlug": slug, "PageTitle": page.Title, "PageType": types.WikiPageTypeSummary,
				"ExistingContent": existingContent, "HasAdditions": "1", "NewContent": newContent,
				"AvailableSlugs":     relatedSlugs.String(),
				"Language":           resolveSlugUpdateLanguage(ctx, updates),
				"CustomInstructions": instructions, "InstructionScope": "wiki_content",
			}
			repaired, repairErr := s.generateWithTemplate(ctx, chatModel, agent.WikiPageModifyUserPrompt, inputs)
			if repairErr != nil {
				return false, affectedType, true, false, repairErr
			}
			repaired = slugHandles.decodeContent(repaired)
			repairedLine, repairedBody := splitSummaryLine(repaired)
			if strings.TrimSpace(repairedBody) == "" {
				return false, affectedType, true, false, errWikiRewriteQuality
			}
			body = repairedBody
			if repairedLine != "" {
				line = repairedLine
			}
		}
		page.Content = body
		page.Summary = line
		page.PageType = types.WikiPageTypeSummary
		page.SourceRefs = appendUnique(page.SourceRefs, summaryUpdate.SourceRef)
		// Summary pages don't carry chunk-level citations (they are document-
		// level synopses generated from the whole content). Clear any stale
		// chunk refs that may remain if this slug was once an entity page
		// and got converted to a summary page.
		page.ChunkRefs = types.StringArray{}
		changed = true

		if err = s.checkWikiPageRetrySources(ctx, kbID, updates); err != nil {
			return false, "", false, false, err
		}
		if exists {
			// A summary rewrite can drop table rows too, and the refusal has
			// the same meaning here: the page kept its previous body, so this
			// slug's contribution never landed and its documents must survive
			// the trim phase. Classify the explicit signal; do not read it off
			// the page version.
			_, writeErr := s.wikiService.UpdatePage(ctx, page)
			updateDeferred, err = classifyWikiPageWrite(writeErr)
		} else {
			updateDeferred, err = s.createWikiPageOrUpdate(ctx, ctx, page)
		}
		return changed, affectedType, false, updateDeferred, err
	}

	canWriteSections := types.WikiPageProgressCommitFromContext(ctx) != nil &&
		(len(additions) > 0 || len(retracts) > 0) &&
		(page.ContributionVersion > 0 || !exists ||
			page.PageType == types.WikiPageTypeEntity || page.PageType == types.WikiPageTypeConcept)
	writeSections := func() (bool, string, bool, bool, error) {
		writeErr := s.writeWikiSourceSections(ctx, page, exists, updates, retracts, additions, batchCtx)
		return writeErr == nil, affectedType, len(additions) > 0 && writeErr != nil, false, writeErr
	}
	if canWriteSections && wikiNeedsSourceSections(page, additions) {
		return writeSections()
	}

	var remainingSourcesContent strings.Builder
	// remainingSourceCount separates "the page lost every source" (the only
	// case where collapsing to the empty-page notice is correct) from "its
	// source is still attached but shrank". The builder cannot answer that:
	// inside the retract branch it receives a sentinel line when nothing
	// remains, so Len() is always non-zero there.
	var remainingSourceCount int
	var deletedContent strings.Builder
	var relatedSlugs strings.Builder
	var newContentBuilder strings.Builder
	var sharedSourceContexts strings.Builder
	var docTitles []string

	language := resolveSlugUpdateLanguage(ctx, updates)

	if len(retracts) > 0 {
		for _, r := range retracts {
			fmt.Fprintf(&deletedContent, "<document>\n<title>%s</title>\n<content>\n%s\n</content>\n</document>\n\n", r.DocTitle, r.RetractDocContent)
		}

		retractKIDs := make(map[string]bool)
		for _, r := range retracts {
			retractKIDs[r.KnowledgeID] = true
		}

		for _, ref := range page.SourceRefs {
			refKnowledgeID, refTitle := types.ParseWikiSourceRef(ref)
			if refKnowledgeID == "" {
				continue
			}
			if refTitle == "" {
				// Legacy bare refs carry no title; the ID is the only label
				// available for the retract prompt.
				refTitle = refKnowledgeID
			}

			if retractKIDs[refKnowledgeID] {
				continue
			}

			if content := batchCtx.SummaryContentByKnowledgeID(ctx, refKnowledgeID); content != "" {
				fmt.Fprintf(&remainingSourcesContent, "<document>\n<title>%s</title>\n<content>\n%s\n</content>\n</document>\n\n", refTitle, content)
			} else {
				fmt.Fprintf(&remainingSourcesContent, "<document>\n<title>%s</title>\n<content>\n(summary not available)\n</content>\n</document>\n\n", refTitle)
			}
			remainingSourceCount++
		}
		if remainingSourcesContent.Len() == 0 {
			remainingSourcesContent.WriteString("(no remaining sources)")
		}

		newRefs := types.StringArray{}
		for _, ref := range page.SourceRefs {
			if !retractKIDs[types.WikiSourceKnowledgeID(ref)] {
				newRefs = append(newRefs, ref)
			}
		}
		page.SourceRefs = newRefs
	}

	if len(additions) > 0 {
		// Resolve SourceChunks → chunk contents in a single batched query per
		// knowledge ID, so the <new_information> block can quote the chunks
		// verbatim instead of relying on the short Details paraphrase.
		chunkContentByID := s.resolveCitedChunks(ctx, tenantID, additions)
		// A document summary is shared by every page derived from that document.
		// Render a deterministic, de-duplicated block before any page-specific
		// metadata so provider prefix caches can reuse it across parallel reduce
		// calls.
		sourceContextByRef := make(map[string]string)

		for _, add := range additions {
			cited := collectCitedChunkContent(add.SourceChunks, chunkContentByID)
			// Frame the chunks with the document-level summary body so the
			// editor model knows BOTH what the document is about AND what
			// kind of document it is (resume vs announcement vs product
			// page vs schedule). The one-sentence headline alone was too
			// terse to keep the editor grounded on longer or multi-topic
			// source documents, and calibrating tone (self-reported vs
			// third-party authoritative) benefits from the richer context.
			sourceCtx := strings.TrimSpace(add.DocSummary)
			if sourceCtx != "" {
				contextKey := add.SourceRef
				if contextKey == "" {
					contextKey = add.KnowledgeID + "\x00" + add.DocTitle
				}
				sourceContextByRef[contextKey] = fmt.Sprintf(
					"<document>\n<title>%s</title>\n<context>\n%s\n</context>\n</document>\n",
					add.DocTitle, sourceCtx,
				)
			}
			if cited != "" {
				fmt.Fprintf(&newContentBuilder,
					"<document>\n<title>%s</title>\n<content>\n**%s**: %s\n\n%s\n</content>\n</document>\n\n",
					add.DocTitle, add.Item.Name, add.Item.Description, cited)
			} else {
				// Fallback: no citations available (legacy path, citation pass
				// failed, or bad chunk IDs were filtered out) — stick with
				// the short Details summary so the page still gets real text.
				fmt.Fprintf(&newContentBuilder,
					"<document>\n<title>%s</title>\n<content>\n**%s**: %s\n\n%s\n</content>\n</document>\n\n",
					add.DocTitle, add.Item.Name, add.Item.Description, add.Item.Details)
			}
			docTitles = appendUnique(docTitles, add.DocTitle)

			for _, alias := range add.Item.Aliases {
				page.Aliases = appendUnique(page.Aliases, alias)
			}
			page.SourceRefs = appendUnique(page.SourceRefs, add.SourceRef)

			if page.Title == "" {
				page.Title = add.Item.Name
			}
			if page.PageType == "" {
				page.PageType = add.Type
			}
		}

		contextKeys := make([]string, 0, len(sourceContextByRef))
		for key := range sourceContextByRef {
			contextKeys = append(contextKeys, key)
		}
		sort.Strings(contextKeys)
		for _, key := range contextKeys {
			sharedSourceContexts.WriteString(sourceContextByRef[key])
		}
	}

	if len(additions) > 0 || len(retracts) > 0 {
		titles := batchCtx.SlugTitleMany(ctx, []string(page.OutLinks))

		// slugHandles escape high-entropy slugs behind short reference handles
		// (ref-1, ref-2, …) for the editor LLM, then translates them back to
		// real slugs after generation (see decodeContent below).
		slugHandles := newWikiSlugHandles()

		// Escape every out-link slug behind a request-local handle so the editor
		// never has to retype a real slug — this is where UUID-based summary
		// slugs (summary/<uuid>) got mangled into 404-ing links. Both the
		// <valid_wiki_links> listing AND the [[...]] refs already present in
		// <existing_page_content> use the SAME handle table, so the
		// model sees one consistent, copy-safe identifier space; we translate
		// the handles back to real slugs after generation.
		known := make(map[string]struct{}, len(page.OutLinks))
		for _, outSlug := range page.OutLinks {
			known[outSlug] = struct{}{}
			slugHandles.handle(outSlug) // pre-assign for stable ordering
		}
		for _, outSlug := range page.OutLinks {
			if title := titles[outSlug]; title != "" {
				fmt.Fprintf(&relatedSlugs, "- %s (%s)\n", slugHandles.handle(outSlug), title)
			}
		}

		// Older generated pages may still contain short chunk aliases such as
		// [c003]. They are internal ingest metadata; keep the editor context
		// clean so a subsequent update cannot copy them into rewritten prose.
		existingContent := stripWikiInlineChunkCitations(page.Content)
		existingContent = slugHandles.encodeContent(existingContent, known)
		if !exists || existingContent == "" {
			existingContent = "(New page)"
		}

		hasAdditionsStr := ""
		if len(additions) > 0 {
			hasAdditionsStr = "1"
		}
		hasRetractionsStr := ""
		if len(retracts) > 0 {
			hasRetractionsStr = "1"
		}
		hasRemainingSourcesStr := ""
		if remainingSourceCount > 0 {
			hasRemainingSourcesStr = "1"
		}

		// Fall back gracefully if title/type are still unset (shouldn't happen
		// for well-formed updates — both get populated from `additions` above,
		// and retract-only paths require an existing page — but stay defensive
		// so we never feed the LLM an empty identity block).
		pageTitle := page.Title
		if pageTitle == "" {
			pageTitle = slug
		}
		pageType := string(page.PageType)
		if pageType == "" {
			pageType = "wiki page"
		}
		pageAliases := strings.Join(page.Aliases, ", ")

		var updatedContent string
		updatedContent, err = s.generateWithTemplate(ctx, chatModel, agent.WikiPageModifyUserPrompt, map[string]string{
			"HasAdditions":            hasAdditionsStr,
			"HasRetractions":          hasRetractionsStr,
			"HasRemainingSources":     hasRemainingSourcesStr,
			"PageSlug":                slug,
			"PageTitle":               pageTitle,
			"PageType":                pageType,
			"PageAliases":             pageAliases,
			"ExistingContent":         existingContent,
			"SharedSourceContexts":    sharedSourceContexts.String(),
			"NewContent":              newContentBuilder.String(),
			"DeletedContent":          deletedContent.String(),
			"RemainingSourcesContent": remainingSourcesContent.String(),
			"AvailableSlugs":          relatedSlugs.String(),
			"Language":                language,
			"CustomInstructions":      batchCtx.ContentInstructions,
			"InstructionScope":        "wiki_content",
		})

		if ctx.Err() != nil {
			return false, "", false, false, ctx.Err()
		}

		// Account for all five rendered inputs, including continuation history.
		// A context overflow needs a different representation, never a replay.
		if canWriteSections && wikiRewriteTooLarge(err) {
			return writeSections()
		}

		// 持久回执不能把模型失败或空输出当作已完成，否则重启后将永远跳过此页。
		if types.WikiPageProgressCommitFromContext(ctx) != nil &&
			(err != nil || strings.TrimSpace(updatedContent) == "") {
			if err == nil {
				err = errors.New("wiki page model returned empty content")
			}
			return false, affectedType, len(additions) > 0, false, err
		}
		if err == nil && updatedContent != "" {
			// Translate request-local handles (ref-N) the model copied from the
			// encoded context back to their real slugs BEFORE the content is
			// parsed/stored, so out_links reflect real pages again.
			updatedContent = slugHandles.decodeContent(updatedContent)
			updatedSummary, updatedBody := splitSummaryLine(updatedContent)
			if updatedBody != "" {
				page.Content = updatedBody
			} else {
				page.Content = updatedContent
			}
			if updatedSummary != "" {
				page.Summary = updatedSummary
			}
			changed = true
		} else if err != nil {
			logger.Warnf(ctx, "wiki ingest: update/retract failed for slug %s: %v", slug, err)
			// Flag addition failures so the batch can sanitize stale
			// [[slug]] references in the doc's summary page and keep the
			// missing page out of finalize processing.
			// Retract-only failures don't poison anything (they leave
			// the existing page unchanged), so don't flag those.
			if len(additions) > 0 {
				additionFailed = true
			}
			// Preserve the error so the owning documents are retried rather than
			// marked complete while their page contribution is missing.
		}
	}

	// Apply the batch taxonomy plan, but only to pages that aren't already
	// filed — so brand-new pages get a coherent folder while previously-filed
	// or user-moved pages keep their placement (manual edits are authoritative).
	// The page's category_path cache is derived from folder_id downstream by
	// CreatePage/UpdatePage, so assigning the folder id is sufficient here.
	if page.FolderID == "" && batchCtx != nil {
		if fid := batchCtx.PlannedFolderID[slug]; fid != "" {
			page.FolderID = fid
		}
	}

	if changed {
		if err = s.checkWikiPageRetrySources(ctx, kbID, updates); err != nil {
			return false, "", false, false, err
		}
		// Refresh chunk refs in-place on the page so they persist alongside
		// the rest of the row. Retract-only updates (no additions) preserve
		// the existing refs; addition rounds append the newly-cited chunks
		// on top of what was already there, deduplicated.
		page.ChunkRefs = mergeChunkRefs(page.ChunkRefs, additions)
		if exists {
			// A retraction removes a deleted document's contribution on
			// purpose, so this write is allowed to drop the table rows that
			// contribution owned. Saying so explicitly is what lets the choke
			// point in UpdatePage refuse an accidental truncation everywhere
			// else; without it a retract round would be refused and the stale
			// content would stay on the page for good.
			writeCtx := ctx
			if len(retracts) > 0 {
				writeCtx = types.WithWikiShrinkAllowed(ctx)
			}
			// UpdatePage refuses a machine rewrite that drops too many table
			// rows still on the page and says so with
			// ErrWikiWriteDroppedTableRows. That refusal is not a failure — the
			// page is intact and this caller did nothing wrong — but it does
			// mean this slug's contribution never landed, and its documents
			// must be kept for a later batch. The version cannot stand in for
			// that signal: a successful write that changes nothing
			// user-visible leaves `version` alone too (see the version-bump
			// policy in wiki_page.go), so only the explicit refusal is
			// classified as deferred.
			_, updateErr := s.wikiService.UpdatePage(writeCtx, page)
			updateDeferred, err = classifyWikiPageWrite(updateErr)
		} else {
			writeCtx := ctx
			if len(retracts) > 0 {
				writeCtx = types.WithWikiShrinkAllowed(ctx)
			}
			updateDeferred, err = s.createWikiPageOrUpdate(ctx, writeCtx, page)
		}
		return true, affectedType, additionFailed, updateDeferred, err
	}

	return false, "", additionFailed, false, err
}

// createWikiPageOrUpdate persists a page the exists snapshot said was
// missing. When a concurrent batch created the same slug after the
// snapshot, GetOrCreatePage reports created=false and the content is
// applied through the normal versioned UpdatePage instead of failing
// the batch on the unique-key conflict (Tencent/WeKnora#5656).
func (s *wikiIngestService) createWikiPageOrUpdate(
	ctx, writeCtx context.Context, page *types.WikiPage,
) (updateDeferred bool, err error) {
	existing, created, err := s.wikiService.GetOrCreatePage(ctx, page)
	if err != nil {
		return false, err
	}
	if created {
		return false, nil
	}
	// Persistent progress writes require a fresh progress snapshot; once a
	// concurrent batch creates the page first, force a merge retry instead of
	// issuing a guaranteed-conflict UpdatePage round-trip.
	if types.WikiPageProgressCommitFromContext(writeCtx) != nil {
		return false, apprepo.ErrWikiPageConflict
	}
	// Lost the slug race: adopt the winner's identity so the versioned
	// update below targets the stored row, and snapshot it so the
	// conflict check in UpdatePage compares against the row just read.
	page.ID = existing.ID
	page.Version = existing.Version
	writeCtx = types.WithWikiPageWriteSnapshot(writeCtx, existing)
	_, writeErr := s.wikiService.UpdatePage(writeCtx, page)
	return classifyWikiPageWrite(writeErr)
}

// classifyWikiPageWrite turns the result of one guarded UpdatePage call into
// the reduce phase's (updateDeferred, err) pair.
//
// ErrWikiWriteDroppedTableRows means the row guard refused the write: the page
// was not modified, but nothing failed, so the caller must keep this slug's
// contributing documents for a later batch (updateDeferred) instead of
// reporting an error. Every other outcome — including a successful write that
// only refreshed bookkeeping and therefore did not bump `version` — was
// applied and is not deferred.
func classifyWikiPageWrite(updateErr error) (deferred bool, err error) {
	if errors.Is(updateErr, ErrWikiWriteDroppedTableRows) {
		return true, nil
	}
	return false, updateErr
}

// mergeChunkRefs unions the chunk IDs currently on the page with the ones
// cited by this batch's additions, preserving insertion order and dropping
// duplicates. Empty strings are filtered out so a malformed source_chunks
// array can't leave junk in the column.
//
// A retract round with no additions leaves the current refs untouched —
// retract-only paths don't carry chunk IDs (only knowledge IDs), and we
// can't surgically filter without that info. The next time the slug is
// re-materialized via additions the fresh chunks will overlay on top.
func mergeChunkRefs(current types.StringArray, additions []SlugUpdate) types.StringArray {
	seen := make(map[string]bool, len(current))
	out := make(types.StringArray, 0, len(current))
	for _, id := range current {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, add := range additions {
		for _, chunkID := range add.SourceChunks {
			if chunkID == "" || seen[chunkID] {
				continue
			}
			seen[chunkID] = true
			out = append(out, chunkID)
		}
	}
	return out
}

// endWikiDocumentSpan 在文档真正结算后结束追踪；批尾不得再次覆盖已结束的成功结果。
func (s *wikiIngestService) endWikiDocumentSpan(
	ctx context.Context, r *docIngestResult, failedAdditionSlugs map[string]struct{},
) {
	if r == nil || r.WikiSpan == nil {
		return
	}
	writtenPages := make([]map[string]string, 0, len(r.Pages))
	droppedPages := make([]map[string]string, 0)
	for _, p := range r.Pages {
		entry := map[string]string{
			"slug":  p.Slug,
			"title": previewText(p.Title, 80),
		}
		if _, bad := failedAdditionSlugs[p.Slug]; bad {
			droppedPages = append(droppedPages, entry)
			continue
		}
		writtenPages = append(writtenPages, entry)
	}
	output := types.JSONMap{
		"pages_written":         len(writtenPages),
		"pages_dropped":         len(droppedPages),
		"pages_total":           len(r.Pages),
		"failed_slug_writes":    len(failedAdditionSlugs),
		"pages_written_preview": writtenPages,
	}
	if len(droppedPages) > 0 {
		output["pages_dropped_preview"] = droppedPages
	}
	for k, v := range r.MapStats {
		output[k] = v
	}
	spanCtx, cancel := wikiIngestCleanupContext(ctx)
	defer cancel()
	s.tracker().EndSpan(spanCtx, r.WikiSpan, output)
}
