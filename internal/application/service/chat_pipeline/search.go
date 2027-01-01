package chatpipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// PluginSearch implements search functionality for chat pipeline
type PluginSearch struct {
	knowledgeBaseService  interfaces.KnowledgeBaseService
	knowledgeService      interfaces.KnowledgeService
	chunkService          interfaces.ChunkService
	config                *config.Config
	webSearchService      interfaces.WebSearchService
	tenantService         interfaces.TenantService
	sessionService        interfaces.SessionService
	webSearchStateService interfaces.WebSearchStateService
	webSearchProviderRepo interfaces.WebSearchProviderRepository
}

func NewPluginSearch(eventManager *EventManager,
	knowledgeBaseService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
	chunkService interfaces.ChunkService,
	config *config.Config,
	webSearchService interfaces.WebSearchService,
	tenantService interfaces.TenantService,
	sessionService interfaces.SessionService,
	webSearchStateService interfaces.WebSearchStateService,
	webSearchProviderRepo interfaces.WebSearchProviderRepository,
) *PluginSearch {
	res := &PluginSearch{
		knowledgeBaseService:  knowledgeBaseService,
		knowledgeService:      knowledgeService,
		chunkService:          chunkService,
		config:                config,
		webSearchService:      webSearchService,
		tenantService:         tenantService,
		sessionService:        sessionService,
		webSearchStateService: webSearchStateService,
		webSearchProviderRepo: webSearchProviderRepo,
	}
	eventManager.Register(res)
	return res
}

// ActivationEvents returns the event types this plugin handles
func (p *PluginSearch) ActivationEvents() []types.EventType {
	return []types.EventType{types.CHUNK_SEARCH}
}

// OnEvent handles search events in the chat pipeline
func (p *PluginSearch) OnEvent(ctx context.Context,
	eventType types.EventType, chatManage *types.ChatManage, next func() *PluginError,
) *PluginError {
	// Check if we have search targets or web search enabled
	hasKBTargets := types.HasKnowledgeRetrievalScope(
		chatManage.SearchTargets,
		chatManage.KnowledgeBaseIDs,
		chatManage.KnowledgeIDs,
	)
	if !hasKBTargets && !chatManage.WebSearchEnabled {
		pipelineError(ctx, "Search", "kb_not_found", map[string]interface{}{
			"session_id": chatManage.SessionID,
		})
		return nil
	}

	pipelineInfo(ctx, "Search", "input", map[string]interface{}{
		"session_id":     chatManage.SessionID,
		"rewrite_query":  chatManage.RewriteQuery,
		"search_targets": len(chatManage.SearchTargets),
		"tenant_id":      chatManage.TenantID,
		"web_enabled":    chatManage.WebSearchEnabled,
	})

	// Run KB search and web search concurrently
	pipelineInfo(ctx, "Search", "plan", map[string]interface{}{
		"search_targets":    len(chatManage.SearchTargets),
		"embedding_top_k":   chatManage.EmbeddingTopK,
		"vector_threshold":  chatManage.VectorThreshold,
		"keyword_threshold": chatManage.KeywordThreshold,
	})
	var wg sync.WaitGroup
	var mu sync.Mutex
	allResults := make([]*types.SearchResult, 0)
	var kbSearchErr error

	wg.Add(2)
	// Goroutine 1: Knowledge base search using SearchTargets
	go func() {
		defer wg.Done()
		kbResults, err := p.searchByTargets(ctx, chatManage)
		kbSearchErr = err
		if len(kbResults) > 0 {
			mu.Lock()
			allResults = append(allResults, kbResults...)
			mu.Unlock()
		}
	}()

	// Goroutine 2: Web search (if enabled)
	go func() {
		defer wg.Done()
		webResults := p.searchWebIfEnabled(ctx, chatManage)
		if len(webResults) > 0 {
			mu.Lock()
			allResults = append(allResults, webResults...)
			mu.Unlock()
		}
	}()

	wg.Wait()
	if kbSearchErr != nil && len(allResults) == 0 {
		pipelineError(ctx, "Search", "kb_search_failed", map[string]interface{}{
			"error": kbSearchErr.Error(),
		})
		return ErrSearch.WithError(kbSearchErr)
	}
	if kbSearchErr != nil {
		pipelineWarn(ctx, "Search", "kb_search_partial_failure", map[string]interface{}{
			"error":        kbSearchErr.Error(),
			"result_count": len(allResults),
		})
	}

	chatManage.SearchResult = allResults

	logSearchScoreSample(ctx, "result_score_before_normalize", chatManage.SearchResult)

	// If recall is low, attempt query expansion with keyword-focused search
	if chatManage.EnableQueryExpansion && len(chatManage.SearchResult) < max(1, chatManage.EmbeddingTopK) {
		expResults := p.runQueryExpansion(ctx, chatManage)
		if len(expResults) > 0 {
			chatManage.SearchResult = append(chatManage.SearchResult, expResults...)
		}
	}

	logSearchScoreSample(ctx, "final_score", chatManage.SearchResult)

	// Return if we have results
	if len(chatManage.SearchResult) != 0 {
		pipelineInfo(ctx, "Search", "output", map[string]interface{}{
			"session_id":   chatManage.SessionID,
			"result_count": len(chatManage.SearchResult),
		})
		return next()
	}
	pipelineWarn(ctx, "Search", "output", map[string]interface{}{
		"session_id":   chatManage.SessionID,
		"result_count": 0,
	})
	return ErrSearchNothing
}

// getSearchResultFromHistory retrieves relevant knowledge references from chat history
func getSearchResultFromHistory(chatManage *types.ChatManage) []*types.SearchResult {
	if len(chatManage.History) == 0 {
		return nil
	}
	// Search history in reverse chronological order
	for i := len(chatManage.History) - 1; i >= 0; i-- {
		if len(chatManage.History[i].KnowledgeReferences) > 0 {
			// Mark all references as history matches
			for _, reference := range chatManage.History[i].KnowledgeReferences {
				reference.MatchType = types.MatchTypeHistory
			}
			return chatManage.History[i].KnowledgeReferences
		}
	}
	return nil
}

func removeDuplicateResults(results []*types.SearchResult) []*types.SearchResult {
	seen := make(map[string]bool)
	contentSig := make(map[string]*types.SearchResult) // sig -> first chunk
	var uniqueResults []*types.SearchResult
	for _, r := range results {
		// Only deduplicate by exact chunk ID — do NOT treat shared ParentChunkID
		// as duplicates, because different child chunks of the same parent carry
		// different content segments that may all be relevant.
		if seen[r.ID] {
			logger.Debugf(context.Background(), "Dedup: chunk %s removed due to duplicate ID", r.ID)
			continue
		}
		sig := buildContentSignature(r.Content)
		if sig != "" {
			if firstChunk, exists := contentSig[sig]; exists {
				logger.Debugf(context.Background(),
					"Dedup: chunk %s removed due to content signature (dup of %s, sig prefix: %.50s...)",
					r.ID, firstChunk.ID, sig)
				searchutil.InheritImageEvidence(firstChunk, r)
				continue
			}
			contentSig[sig] = r
		}
		seen[r.ID] = true
		uniqueResults = append(uniqueResults, r)
	}
	return uniqueResults
}

func buildContentSignature(content string) string {
	return searchutil.BuildContentSignature(content)
}

// removePartialOverlaps drops chunks whose content is largely contained within
// a higher-scored chunk, even across different knowledge sources. This catches
// cross-KB duplicates and near-duplicates that exact-signature dedup misses.
//
// Two thresholds are used:
//   - Substring containment: if the normalized short text is a literal substring
//     of the normalized long text, the shorter chunk is removed.
//   - Token overlap coefficient >= 0.85, and only when the shorter text's
//     tokens are almost a subset of the longer text's (shorter-only fraction
//     at most maxShorterOnlyFraction). Overlap alone is not enough: shared
//     boilerplate can clear 0.85 while each side still has its own
//     requirement, number, or conclusion. Only applied when the two token
//     sets are within maxOverlapSizeRatio of each other: near-duplicates are
//     of similar size, while a long web page or parent chunk shares most
//     words with any short chunk on its topic.
//
// Each text is tokenized once; tokenizing both sides of every pair ran jieba
// O(n²) times over parent- and page-sized texts before the first token of
// the answer.
//
// The input slice MUST already be deduplicated by ID/signature. Within each
// pair the chunk with the lower score is the candidate for removal; ties are
// broken by content length (longer wins).
func removePartialOverlaps(ctx context.Context, results []*types.SearchResult) []*types.SearchResult {
	const (
		overlapThreshold    = 0.85
		maxOverlapSizeRatio = 3
		// maxShorterOnlyFraction is the largest share of the shorter token set
		// that may be missing from the longer set and still count as one fact.
		// It sits far below the 0.15 residue the overlap coefficient allows, so
		// boilerplate cannot hide a requirement, a number, or a conclusion.
		maxShorterOnlyFraction = 0.02
	)

	if len(results) <= 1 {
		return results
	}

	type normEntry struct {
		norm   string
		result *types.SearchResult
		tokens map[string]struct{} // built on first use
	}
	tokensOf := func(e *normEntry) map[string]struct{} {
		if e.tokens == nil {
			e.tokens = searchutil.TokenizeSimple(e.result.Content)
		}
		return e.tokens
	}

	entries := make([]normEntry, 0, len(results))
	for _, r := range results {
		entries = append(entries, normEntry{
			norm:   searchutil.NormalizeContent(r.Content),
			result: r,
		})
	}

	removed := make(map[int]bool)

	for i := 0; i < len(entries); i++ {
		if removed[i] {
			continue
		}
		for j := i + 1; j < len(entries); j++ {
			if removed[j] {
				continue
			}

			a, b := entries[i], entries[j]

			shortIdx, longIdx := i, j
			if len(a.norm) > len(b.norm) {
				shortIdx, longIdx = j, i
			}

			contained := searchutil.IsContentContained(
				entries[shortIdx].norm, entries[longIdx].norm,
			)

			if !contained {
				shortTokens, longTokens := tokensOf(&entries[shortIdx]), tokensOf(&entries[longIdx])
				small, large := min(len(shortTokens), len(longTokens)), max(len(shortTokens), len(longTokens))
				if small*maxOverlapSizeRatio < large ||
					searchutil.TokenOverlapRatio(shortTokens, longTokens) < overlapThreshold {
					continue
				}
				// Drop only when the longer chunk actually carries the shorter
				// one's tokens. A pair where each side has its own tokens is kept.
				if shorterOnlyFraction(shortTokens, longTokens) > maxShorterOnlyFraction {
					continue
				}
			}

			victim := shortIdx
			if entries[shortIdx].result.Score > entries[longIdx].result.Score {
				victim = longIdx
			}
			removed[victim] = true

			keptIdx := i
			if victim == i {
				keptIdx = j
			}
			searchutil.InheritImageEvidence(entries[keptIdx].result, entries[victim].result)
			pipelineInfo(ctx, "Merge", "partial_overlap_drop", map[string]interface{}{
				"kept_id":    entries[keptIdx].result.ID,
				"dropped_id": entries[victim].result.ID,
				"contained":  contained,
			})
			if victim == i {
				break
			}
		}
	}

	out := make([]*types.SearchResult, 0, len(results)-len(removed))
	for i, e := range entries {
		if !removed[i] {
			out = append(out, e.result)
		}
	}
	return out
}

// shorterOnlyFraction is the share of short's tokens that do not appear in long.
// An empty short set is not evidence that long carries it.
func shorterOnlyFraction(short, long map[string]struct{}) float64 {
	if len(short) == 0 {
		return 1
	}
	only := 0
	for tok := range short {
		if _, ok := long[tok]; !ok {
			only++
		}
	}
	return float64(only) / float64(len(short))
}

func logSearchScoreSample(ctx context.Context, action string, results []*types.SearchResult) {
	const maxLogRows = 8
	limit := min(maxLogRows, len(results))
	for i := 0; i < limit; i++ {
		r := results[i]
		pipelineInfo(ctx, "Search", action, map[string]interface{}{
			"index":      i,
			"chunk_id":   r.ID,
			"score":      fmt.Sprintf("%.4f", r.Score),
			"match_type": r.MatchType,
		})
	}
	if len(results) > limit {
		pipelineInfo(ctx, "Search", action+"_summary", map[string]interface{}{
			"total":     len(results),
			"logged":    limit,
			"truncated": len(results) - limit,
		})
	}
}

// targetReportsEmbedFailure reports whether an embedding failure for a KB should
// be recorded as a retrieval error. Wiki/graph-only KBs have no vector or keyword
// index to degrade into; HybridSearch returns empty without error. When KB metadata
// is unavailable, callers still attempt keyword-degraded search.
func targetReportsEmbedFailure(kb *types.KnowledgeBase) bool {
	if kb == nil {
		return false
	}
	if kb.Type == types.KnowledgeBaseTypeFAQ {
		return true
	}
	if kb.IsKeywordEnabled() {
		return false
	}
	return kb.IsVectorEnabled()
}

// imageQueryEmbedder is the optional capability of a knowledge base service
// that can embed a query image. It is asserted rather than added to
// interfaces.KnowledgeBaseService so adapters and test doubles that only serve
// text queries keep compiling.
type imageQueryEmbedder interface {
	GetQueryImageEmbedding(ctx context.Context, kbID string, img []byte) ([]float32, error)
}

// queryVector embeds the query for vector recall. A query image takes the
// image vector space the index stored image_vector chunks in; text otherwise.
// An image the model cannot embed is an error, never a silent text fallback:
// the caller asked to match a picture, and a text query answers something else.
func (p *PluginSearch) queryVector(
	ctx context.Context, kbID, queryText string, queryImage []byte,
) ([]float32, error) {
	if len(queryImage) == 0 {
		return p.knowledgeBaseService.GetQueryEmbedding(ctx, kbID, queryText)
	}
	imageEmbedder, ok := p.knowledgeBaseService.(imageQueryEmbedder)
	if !ok {
		return nil, fmt.Errorf("this deployment cannot embed a query image: %w", embedding.ErrImagesUnsupported)
	}
	return imageEmbedder.GetQueryImageEmbedding(ctx, kbID, queryImage)
}

// splitFullKBIDsByFAQ partitions full-KB targets into FAQ bases and document
// bases. FAQ bases are indexed for semantic search only, while document bases
// add keyword recall; retrieving them in separate HybridSearch calls keeps the
// FAQ vector scores out of the document vector+keyword RRF ranking.
func splitFullKBIDsByFAQ(kbIDs []string, kbMap map[string]*types.KnowledgeBase) (faqKBIDs, docKBIDs []string) {
	for _, kbID := range kbIDs {
		if kb := kbMap[kbID]; kb != nil && kb.Type == types.KnowledgeBaseTypeFAQ {
			faqKBIDs = append(faqKBIDs, kbID)
			continue
		}
		docKBIDs = append(docKBIDs, kbID)
	}
	return faqKBIDs, docKBIDs
}

// searchByTargets performs KB searches using pre-computed SearchTargets.
// Targets sharing the same model name, endpoint and configured vector dimension
// are grouped even across model IDs. Each group computes one query embedding
// and combines all full-KB targets into a single retrieval call, reducing both
// embedding API calls and DB round-trips.
func (p *PluginSearch) searchByTargets(
	ctx context.Context,
	chatManage *types.ChatManage,
) ([]*types.SearchResult, error) {
	if len(chatManage.SearchTargets) == 0 {
		return nil, nil
	}

	queryText := strings.TrimSpace(chatManage.RewriteQuery)

	// Batch-fetch KB records to determine embedding model grouping.
	// On failure, all targets fall into an empty-key group and HybridSearch
	// computes the embedding per-KB (graceful degradation).
	kbIDs := make([]string, 0, len(chatManage.SearchTargets))
	for _, t := range chatManage.SearchTargets {
		kbIDs = append(kbIDs, t.KnowledgeBaseID)
	}
	var kbList []*types.KnowledgeBase
	kbMap := make(map[string]*types.KnowledgeBase)
	if kbs, err := p.knowledgeBaseService.GetKnowledgeBasesByIDsOnly(ctx, kbIDs); err == nil {
		kbList = kbs
		for _, kb := range kbs {
			if kb != nil {
				kbMap[kb.ID] = kb
			}
		}
	} else {
		pipelineWarn(ctx, "Search", "batch_kb_fetch_error", map[string]interface{}{
			"error": err.Error(),
		})
	}

	// Resolve actual model identities (name + endpoint + configured dimension)
	// so that cross-tenant KBs backed by the same vector space share one
	// embedding computation.
	modelKeyMap := p.knowledgeBaseService.ResolveEmbeddingModelKeys(ctx, kbList)

	groups := make(map[string][]*types.SearchTarget)
	for _, t := range chatManage.SearchTargets {
		key := modelKeyMap[t.KnowledgeBaseID] // empty string if unresolved
		groups[key] = append(groups[key], t)
	}

	pipelineInfo(ctx, "Search", "embedding_groups", map[string]interface{}{
		"total_targets": len(chatManage.SearchTargets),
		"unique_models": len(groups),
	})

	var wg sync.WaitGroup
	var mu sync.Mutex
	var results []*types.SearchResult
	var firstErr error
	var errOnce sync.Once
	recordError := func(err error) {
		if err != nil {
			errOnce.Do(func() { firstErr = err })
		}
	}
	// Keep the wrapped error for a failed search. Partial results expose only
	// stable codes, since an embedding error can contain a provider response body.
	var skipped map[string]types.SearchSkipReason
	recordImageFailure := func(err error, targets ...*types.SearchTarget) {
		recordError(fmt.Errorf("knowledge base %s cannot embed the query image: %w", targets[0].KnowledgeBaseID, err))
		reason := types.SearchSkipImageEmbeddingFailed
		if errors.Is(err, embedding.ErrImagesUnsupported) {
			reason = types.SearchSkipImageEmbeddingUnsupported
		}
		mu.Lock()
		defer mu.Unlock()
		if skipped == nil {
			skipped = make(map[string]types.SearchSkipReason)
		}
		for _, target := range targets {
			skipped[target.KnowledgeBaseID] = reason
		}
	}

	for modelKey, targets := range groups {
		wg.Add(1)
		go func(modelKey string, targets []*types.SearchTarget) {
			defer wg.Done()

			// An image query needs the image vector space; no text embedding can
			// stand in for it. When the model key is unresolved the group cannot
			// share one embedding call, so embed per target rather than letting
			// HybridSearch run with QueryText alone.
			if len(chatManage.QueryImage) > 0 && modelKey == "" && !chatManage.DisableVectorMatch {
				var innerWg sync.WaitGroup
				for _, target := range targets {
					innerWg.Add(1)
					go func(t *types.SearchTarget) {
						defer innerWg.Done()
						emb, err := p.queryVector(ctx, t.KnowledgeBaseID, queryText, chatManage.QueryImage)
						if err != nil {
							recordImageFailure(err, t)
							return
						}
						recordError(p.searchSingleTarget(
							ctx, chatManage, t, queryText, emb, false, &mu, &results,
						))
					}(target)
				}
				innerWg.Wait()
				return
			}

			// Compute embedding once for this model group. When a text query's
			// embedding fails, retain only targets that have a real keyword index;
			// vector-only targets must propagate the failure instead of looking
			// like empty recall. An image query never degrades to text: the
			// picture did not participate in a keyword search.
			var queryEmbedding []float32
			disableVector := chatManage.DisableVectorMatch
			searchableTargets := targets
			if modelKey != "" && !disableVector {
				emb, err := p.queryVector(ctx, targets[0].KnowledgeBaseID, queryText, chatManage.QueryImage)
				if err != nil {
					if len(chatManage.QueryImage) > 0 {
						recordImageFailure(err, targets...)
						pipelineWarn(ctx, "Search", "group_image_embed_failed", map[string]interface{}{
							"model_key":      modelKey,
							"kb_id":          targets[0].KnowledgeBaseID,
							"error":          err.Error(),
							"failed_targets": len(targets),
						})
						return
					}
					searchableTargets = make([]*types.SearchTarget, 0, len(targets))
					for _, target := range targets {
						kb := kbMap[target.KnowledgeBaseID]
						if !targetReportsEmbedFailure(kb) {
							searchableTargets = append(searchableTargets, target)
							continue
						}
						recordError(fmt.Errorf("knowledge base %s has no keyword fallback: %w", target.KnowledgeBaseID, err))
					}
					pipelineWarn(ctx, "Search", "group_embed_degrade_keyword", map[string]interface{}{
						"model_key":        modelKey,
						"kb_id":            targets[0].KnowledgeBaseID,
						"error":            err.Error(),
						"fallback_targets": len(searchableTargets),
						"failed_targets":   len(targets) - len(searchableTargets),
					})
					disableVector = true
				} else {
					queryEmbedding = emb
				}
			}

			// Separate full-KB targets (can be combined into one retrieval)
			// from specific-knowledge targets (need per-target direct loading).
			var fullKBIDs []string
			var knowledgeTargets []*types.SearchTarget
			for _, t := range searchableTargets {
				if t.Type == types.SearchTargetTypeKnowledgeBase && len(t.TagIDs) == 0 {
					fullKBIDs = append(fullKBIDs, t.KnowledgeBaseID)
				} else {
					knowledgeTargets = append(knowledgeTargets, t)
				}
			}

			faqKBIDs, docKBIDs := splitFullKBIDsByFAQ(fullKBIDs, kbMap)

			pipelineInfo(ctx, "Search", "group_plan", map[string]interface{}{
				"model_key":          modelKey,
				"combined_kb_count":  len(fullKBIDs),
				"faq_kb_count":       len(faqKBIDs),
				"doc_kb_count":       len(docKBIDs),
				"individual_targets": len(knowledgeTargets),
				"vector_len":         len(queryEmbedding),
			})

			var innerWg sync.WaitGroup

			// Combined search: separate FAQ bases from document bases. A single
			// HybridSearch call spanning both fuses the FAQ vector-only list with
			// the document vector+keyword lists through weighted RRF, so a FAQ hit
			// can score at most the vector weight while double-hit document chunks
			// score higher, and the MatchCount cut then drops the FAQ before rerank.
			// The agent search tool already keeps FAQ bases on their own call.
			combinedKBIDs := make([][]string, 0, 2)
			if len(docKBIDs) > 0 {
				combinedKBIDs = append(combinedKBIDs, docKBIDs)
			}
			if len(faqKBIDs) > 0 {
				combinedKBIDs = append(combinedKBIDs, faqKBIDs)
			}
			for _, batchKBIDs := range combinedKBIDs {
				innerWg.Add(1)
				go func(kbIDs []string) {
					defer innerWg.Done()

					params := types.SearchParams{
						QueryText:             queryText,
						QueryEmbedding:        queryEmbedding,
						KnowledgeBaseIDs:      kbIDs,
						VectorThreshold:       chatManage.VectorThreshold,
						KeywordThreshold:      chatManage.KeywordThreshold,
						MatchCount:            chatManage.EmbeddingTopK,
						SkipContextEnrichment: true,
						DisableVectorMatch:    disableVector,
						DisableKeywordsMatch:  chatManage.DisableKeywordsMatch,
					}
					res, err := p.knowledgeBaseService.HybridSearch(ctx, kbIDs[0], params)
					if err != nil {
						pipelineWarn(ctx, "Search", "combined_kb_search_error", map[string]interface{}{
							"kb_ids": kbIDs,
							"error":  err.Error(),
						})
						recordError(err)
						return
					}
					pipelineInfo(ctx, "Search", "combined_kb_result", map[string]interface{}{
						"kb_ids":    kbIDs,
						"hit_count": len(res),
					})
					mu.Lock()
					results = append(results, res...)
					mu.Unlock()
				}(batchKBIDs)
			}

			// Individual search: per-target handling for specific-knowledge targets
			for _, target := range knowledgeTargets {
				innerWg.Add(1)
				go func(t *types.SearchTarget) {
					defer innerWg.Done()
					recordError(p.searchSingleTarget(
						ctx, chatManage, t, queryText, queryEmbedding, disableVector, &mu, &results,
					))
				}(target)
			}

			innerWg.Wait()
		}(modelKey, targets)
	}

	wg.Wait()

	// Report each KB once, in request order regardless of which worker finished first.
	if len(skipped) > 0 {
		diag := &types.SearchDiagnostics{}
		for _, target := range chatManage.SearchTargets {
			id := target.KnowledgeBaseID
			if reason, ok := skipped[id]; ok {
				diag.SkippedTargets = append(diag.SkippedTargets, types.SkippedTarget{
					KnowledgeBaseID: id,
					Reason:          reason,
				})
				delete(skipped, id)
			}
		}
		chatManage.SearchDiagnostics = diag
	}

	pipelineInfo(ctx, "Search", "kb_result_summary", map[string]interface{}{
		"total_hits": len(results),
	})
	return results, firstErr
}

// searchSingleTarget performs hybrid retrieval inside one constrained target.
func (p *PluginSearch) searchSingleTarget(
	ctx context.Context,
	chatManage *types.ChatManage,
	t *types.SearchTarget,
	queryText string,
	queryEmbedding []float32,
	disableVector bool,
	mu *sync.Mutex,
	results *[]*types.SearchResult,
) error {
	if t.Type == types.SearchTargetTypeKnowledge && len(t.KnowledgeIDs) == 0 {
		return nil
	}

	vectorThreshold, keywordThreshold := t.RecallThresholds(
		chatManage.VectorThreshold,
		chatManage.KeywordThreshold,
	)
	if t.DisableRecallThresholds {
		pipelineInfo(ctx, "Search", "explicit_scope_threshold_override", map[string]interface{}{
			"kb_id":              t.KnowledgeBaseID,
			"knowledge_id_count": len(t.KnowledgeIDs),
			"tag_id_count":       len(t.TagIDs),
		})
	}
	params := types.SearchParams{
		QueryText:             queryText,
		QueryEmbedding:        queryEmbedding,
		VectorThreshold:       vectorThreshold,
		KeywordThreshold:      keywordThreshold,
		MatchCount:            chatManage.EmbeddingTopK,
		TagIDs:                t.TagIDs,
		ScopeTagIDs:           t.ScopeTagIDs,
		SkipContextEnrichment: true,
		DisableVectorMatch:    disableVector,
		DisableKeywordsMatch:  chatManage.DisableKeywordsMatch,
	}
	if t.Type == types.SearchTargetTypeKnowledge {
		params.KnowledgeIDs = t.KnowledgeIDs
	}
	res, err := p.knowledgeBaseService.HybridSearch(ctx, t.KnowledgeBaseID, params)
	if err != nil {
		pipelineWarn(ctx, "Search", "kb_search_error", map[string]interface{}{
			"kb_id":       t.KnowledgeBaseID,
			"target_type": t.Type,
			"query":       params.QueryText,
			"error":       err.Error(),
		})
		return err
	}
	pipelineInfo(ctx, "Search", "kb_result", map[string]interface{}{
		"kb_id":       t.KnowledgeBaseID,
		"target_type": t.Type,
		"hit_count":   len(res),
	})
	mu.Lock()
	*results = append(*results, res...)
	mu.Unlock()
	return nil
}

// searchWebIfEnabled executes web search when enabled and returns converted results
func (p *PluginSearch) searchWebIfEnabled(ctx context.Context, chatManage *types.ChatManage) []*types.SearchResult {
	if !chatManage.WebSearchEnabled || p.webSearchService == nil || p.tenantService == nil {
		return nil
	}
	tenant, _ := types.TenantInfoFromContext(ctx)
	providerID := chatManage.WebSearchProviderID

	if providerID == "" {
		pipelineWarn(ctx, "Search", "web_config_missing", map[string]interface{}{
			"tenant_id": chatManage.TenantID,
		})
		return nil
	}

	webConfig := types.EffectiveWebSearchConfig(nil)
	if tenant != nil {
		webConfig = types.EffectiveWebSearchConfig(tenant.WebSearchConfig)
	}

	// Apply agent-level web search overrides
	if chatManage.WebSearchMaxResults > 0 {
		webConfig.MaxResults = chatManage.WebSearchMaxResults
	}

	pipelineInfo(ctx, "Search", "web_request", map[string]interface{}{
		"tenant_id":   chatManage.TenantID,
		"provider_id": providerID,
	})
	webCtx, webSpan := langfuse.GetManager().StartSpan(ctx, langfuse.SpanOptions{
		Name: "web_search",
		Input: map[string]interface{}{
			"provider_id": providerID,
			"query":       chatManage.RewriteQuery,
			"max_results": webConfig.MaxResults,
		},
	})
	var webResults []*types.WebSearchResult
	client, err := p.webSearchService.Resolve(webCtx, providerID)
	if err == nil {
		webResults, err = client.Search(webCtx, types.WebSearchRequest{
			Query: chatManage.RewriteQuery, MaxResults: webConfig.MaxResults, IncludeDate: webConfig.IncludeDate,
		})
	}
	webSpan.Finish(map[string]interface{}{
		"hit_count": len(webResults),
	}, nil, err)
	if err != nil {
		pipelineWarn(ctx, "Search", "web_search_error", map[string]interface{}{
			"tenant_id": chatManage.TenantID,
			"error":     err.Error(),
		})
		return nil
	}
	// Build questions using RewriteQuery only
	// questions := []string{strings.TrimSpace(chatManage.RewriteQuery)}
	// Load session-scoped temp KB state from Redis using WebSearchStateRepository
	// tempKBID, seen, ids := p.webSearchStateService.GetWebSearchTempKBState(ctx, chatManage.SessionID)
	// state := &types.WebSearchCompressionState{TempKBID: tempKBID, SeenURLs: seen, KnowledgeIDs: ids}
	// compressed, err := p.webResultCompressor.Compress(ctx, state, questions, webResults, webConfig)
	// if err != nil {
	// 	pipelineWarn(ctx, "Search", "web_compress_error", map[string]interface{}{
	// 		"error": err.Error(),
	// 	})
	// } else {
	// 	webResults = compressed
	// 	// Persist temp KB state back into Redis using WebSearchStateRepository
	// 	p.webSearchStateService.SaveWebSearchTempKBState(
	// 		ctx, chatManage.SessionID, state.TempKBID, state.SeenURLs, state.KnowledgeIDs)
	// }
	res := searchutil.ConvertWebSearchResults(webResults)
	pipelineInfo(ctx, "Search", "web_hits", map[string]interface{}{
		"hit_count": len(res),
	})
	return res
}
