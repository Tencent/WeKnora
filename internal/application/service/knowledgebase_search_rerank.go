package service

import (
	"context"
	"fmt"

	"github.com/Tencent/WeKnora/internal/application/access"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/reranking"
	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// resolveRerankModelID picks the rerank model for a retrieval API request:
// the requested ID, else the tenant RetrievalConfig, else the tenant's active
// purpose/deployment default (falling back to its first active rerank model).
// It returns the ID and its source (types.RerankModelSource*),
// or an empty ID when the tenant has no rerank model.
//
// A requested ID must name an active rerank model of the tenant; anything
// else is the caller's mistake and fails with a bad request instead of
// silently falling back to another model.
func resolveRerankModelID(
	ctx context.Context,
	modelService interfaces.ModelService,
	requested string,
	rc *types.RetrievalConfig,
) (string, string, error) {
	if requested != "" {
		model, err := modelService.GetModelByID(ctx, requested)
		if err != nil || model == nil {
			return "", "", apperrors.NewBadRequestError(
				fmt.Sprintf("rerank model %q not found or not active", requested))
		}
		if model.Type != types.ModelTypeRerank {
			return "", "", apperrors.NewBadRequestError(
				fmt.Sprintf("model %q is a %s model, not a rerank model", requested, model.Type))
		}
		return model.ID, types.RerankModelSourceRequest, nil
	}
	if rc != nil && rc.RerankModelID != "" {
		return rc.RerankModelID, types.RerankModelSourceTenant, nil
	}
	models, err := modelService.ListModels(ctx)
	if err != nil {
		// Auto-detection is best effort: without a model the search still
		// answers, in retrieval order, and the diagnostics say why.
		logger.Warnf(ctx, "Rerank model auto-detection failed: %v", err)
		return "", "", nil
	}
	if model := types.PickDefaultModel(models, types.ModelTypeRerank); model != nil {
		return model.ID, types.RerankModelSourceAuto, nil
	}
	return "", "", nil
}

// HybridSearchWithRerank runs HybridSearch and, when params.Rerank asks for
// it, reranks the fused candidates before cutting to the requested count.
//
// The rerank candidate pool is the top max(top_k, DefaultRetrievalTopK)
// fused chunks, so a small match_count still gives the model a meaningful
// pool to choose from. Context enrichment (parent / nearby / relation
// chunks) runs on the reranked rows only.
func (s *knowledgeBaseService) HybridSearchWithRerank(ctx context.Context,
	id string,
	params types.SearchParams,
) (*types.RetrievalResult, error) {
	var err error
	ctx, err = s.exactSearchContext(ctx, id, params)
	if err != nil {
		return nil, err
	}
	result, err := s.hybridSearchWithRerank(ctx, id, params)
	if err != nil {
		return nil, err
	}
	if _, err := types.CheckExactPublishedDocumentRead(ctx); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *knowledgeBaseService) hybridSearchWithRerank(ctx context.Context,
	id string, params types.SearchParams,
) (*types.RetrievalResult, error) {
	var sourceErr error
	ctx, sourceErr = s.exactSearchContext(ctx, id, params)
	if sourceErr != nil {
		return nil, sourceErr
	}

	if !params.Rerank.IsEnabled() {
		results, err := s.HybridSearch(ctx, id, params)
		if err != nil {
			return nil, err
		}
		out := &types.RetrievalResult{Results: results}
		if params.Rerank != nil {
			out.Meta.Rerank = &types.RerankDiagnostics{
				Outcome:        types.RerankOutcomeDisabled,
				CandidateCount: len(results),
				ResultCount:    len(results),
			}
		}
		return out, nil
	}

	opts := params.Rerank
	params.MatchCount = normalizedMatchCount(params.MatchCount)
	topK := opts.TopK
	if topK <= 0 {
		topK = params.MatchCount
	}
	topK = min(topK, maxRetrievalPoolSize)

	var rc *types.RetrievalConfig
	if tenantInfo, ok := types.TenantInfoFromContext(ctx); ok && tenantInfo != nil {
		rc = tenantInfo.RetrievalConfig
	}
	// Rerank models belong to the caller. A shared KB request executes in
	// the owner's tenant, so resolve models back in the caller's.
	modelCtx := ctx
	if caller := types.CallerFromContext(ctx); caller.TenantID != 0 {
		modelCtx = types.WithExecutionTenant(ctx, caller.TenantID)
	}
	// Resolve before retrieving so a bad model_id costs nothing.
	modelID, modelSource, err := resolveRerankModelID(modelCtx, s.modelService, opts.ModelID, rc)
	if err != nil {
		return nil, err
	}
	threshold := rc.GetEffectiveRerankThreshold()
	if opts.Threshold != nil {
		threshold = *opts.Threshold
	}
	diag := &types.RerankDiagnostics{
		ModelID:            modelID,
		ModelSource:        modelSource,
		Threshold:          threshold,
		EffectiveThreshold: threshold,
	}
	out := &types.RetrievalResult{Meta: types.RetrievalMeta{Rerank: diag}}

	// Recall at least as deep as the rerank asks for: with match_count=5 and
	// rerank.top_k=200 the pool used to stop at the 50-hit floor.
	params.MatchCount = max(params.MatchCount, topK)
	probe := params
	probe.MatchCount = max(probe.MatchCount, types.DefaultRetrievalTopK)
	probe.SkipContextEnrichment = true
	probe.ParentSlotAggregation = new(bool)
	probe.DiversifyParentCandidates = params.UsesParentSlots()
	handled, candidates, err := s.exactRecoveryHybridSearch(ctx, id, probe)
	var pool []*types.IndexWithScore
	if err != nil {
		return nil, err
	}
	if !handled {
		if s.documentACL != nil && s.documentACL.enabled {
			if _, _, _, _, exact := types.ExactPublishedDocumentIdentity(ctx); !exact {
				return nil, access.ErrForbidden
			}
		}
		chunks, err := s.hybridSearchCandidates(ctx, id, params)
		if err != nil {
			return nil, err
		}
		selection := individualChunkSlots
		if params.UsesParentSlots() {
			selection = diverseParentCandidates
		}
		pool = boundedSearchCandidatePool(chunks, selection)
		candidates, err = s.processSearchResultsSelected(ctx, pool,
			max(topK, types.DefaultRetrievalTopK), true, nil, selection)
		if err != nil {
			return nil, err
		}
	} else {
		for _, row := range candidates {
			pool = append(pool, &types.IndexWithScore{
				ChunkID: row.ID, SourceID: row.ID,
				SourceType: types.ChunkSourceType, KnowledgeID: row.KnowledgeID, KnowledgeBaseID: row.KnowledgeBaseID,
				Score: row.Score, MatchType: row.MatchType, IsEnabled: true,
			})
		}
	}
	if len(candidates) == 0 {
		diag.Outcome = types.RerankOutcomeNoCandidates
		return out, nil
	}
	diag.CandidateCount = len(candidates)

	final := s.rerankCandidatesWithParentSlots(modelCtx, modelID, params.QueryText,
		candidates, threshold, topK, diag, params.UsesParentSlots())
	diag.ResultCount = len(final)
	logger.Infof(ctx, "Hybrid search rerank: kb=%s model=%s(%s) outcome=%s candidates=%d results=%d",
		secutils.SanitizeForLog(id), modelID, modelSource, diag.Outcome, len(candidates), len(final))

	if len(final) == 0 {
		out.Results = final
		return out, nil
	}
	out.Results, err = s.refreshRerankedResults(ctx, pool, final, params.SkipContextEnrichment)
	if err != nil {
		return nil, err
	}
	// Diagnostics count scored primary rows, excluding added context chunks.
	returned := make(map[string]bool, len(out.Results))
	for _, row := range out.Results {
		returned[row.ID] = true
	}
	diag.ResultCount = 0
	for _, row := range final {
		if returned[row.ID] {
			diag.ResultCount++
		}
	}
	return out, nil
}

// rerankCandidates reranks candidates with modelID and returns at most topK
// rows. When the model is missing or fails, it records why in diag and
// returns the retrieval order instead.
func (s *knowledgeBaseService) rerankCandidates(
	ctx context.Context,
	modelID, query string,
	candidates []*types.SearchResult,
	threshold float64,
	topK int,
	diag *types.RerankDiagnostics,
) []*types.SearchResult {
	return s.rerankCandidatesWithParentSlots(ctx, modelID, query, candidates, threshold, topK, diag, false)
}

func (s *knowledgeBaseService) rerankCandidatesWithParentSlots(
	ctx context.Context, modelID, query string, candidates []*types.SearchResult,
	threshold float64, topK int, diag *types.RerankDiagnostics, parentSlots bool,
) []*types.SearchResult {
	retrievalOrder := candidates[:min(len(candidates), topK)]
	if parentSlots {
		retrievalOrder = searchutil.CollapseParentSlots(candidates)
		retrievalOrder = retrievalOrder[:min(len(retrievalOrder), topK)]
	}
	if len(candidates) == 0 {
		diag.Outcome = types.RerankOutcomeNoCandidates
		return nil
	}
	if modelID == "" {
		diag.Outcome = types.RerankOutcomeNoModel
		return retrievalOrder
	}
	model, err := s.modelService.GetRerankModel(ctx, modelID)
	if err != nil {
		logger.Warnf(ctx, "Rerank model %s unavailable, keeping retrieval order: %v", modelID, err)
		diag.Outcome = types.RerankOutcomeModelUnavailable
		diag.Error = err.Error()
		return retrievalOrder
	}

	model, err = s.exactRerankModel(ctx, model, query, candidates)
	if err != nil {
		diag.Outcome = types.RerankOutcomeModelError
		diag.Error = "exact_document_rerank_input_unverified"
		return nil
	}

	options := reranking.Options{
		Threshold:        threshold,
		TopK:             topK,
		FallbackMinScore: reranking.DefaultFallbackMinScore,
	}
	if parentSlots {
		options.TopK = 0
		options.DiversifyParents = true
	}
	s.markSkipGeneratedQuestions(ctx, candidates)
	res := reranking.Rerank(ctx, model, query, candidates, options)
	modelSource := diag.ModelSource
	*diag = res.Diagnostics
	diag.ModelID, diag.ModelSource = modelID, modelSource
	if diag.Outcome == types.RerankOutcomeModelError {
		return retrievalOrder
	}
	if parentSlots {
		grouped := searchutil.CollapseParentSlots(res.Results)
		picks := reranking.SelectMMR(ctx, grouped, min(topK, len(grouped)), reranking.DefaultMMRLambda)
		final := make([]*types.SearchResult, 0, len(picks))
		for _, index := range picks {
			final = append(final, grouped[index])
		}
		return final
	}
	return res.Results
}

// refreshRerankedResults revalidates scored rows and optionally adds context.
// A model call can outlive document cancellation, disablement or an edit, so
// callers skipping enrichment must still pass the same revision and read fences.
func (s *knowledgeBaseService) refreshRerankedResults(
	ctx context.Context,
	pool []*types.IndexWithScore,
	reranked []*types.SearchResult,
	skipEnrichment bool,
) ([]*types.SearchResult, error) {
	if _, _, _, _, exact := types.ExactPublishedDocumentIdentity(ctx); !exact && s.personalRecovery != nil &&
		len(reranked) > 0 {
		bundle, err := s.personalRecovery.preparePublishedReadBundle(ctx, reranked)
		if err != nil {
			return nil, err
		}
		if bundle != nil {
			var out []*types.SearchResult
			visited := make(map[string]bool)
			for _, row := range reranked {
				if visited[row.KnowledgeID] {
					continue
				}
				visited[row.KnowledgeID] = true
				doc := bundle.documents[row.KnowledgeID]
				var localPool []*types.IndexWithScore
				var localResults []*types.SearchResult
				for _, candidate := range pool {
					if candidate.KnowledgeID == row.KnowledgeID {
						localPool = append(localPool, candidate)
					}
				}
				for _, candidate := range reranked {
					if candidate.KnowledgeID == row.KnowledgeID {
						localResults = append(localResults, candidate)
					}
				}
				rows, err := s.refreshRerankedResults(doc.ctx, localPool, localResults, skipEnrichment)
				if err != nil {
					return nil, err
				}
				out = append(out, rows...)
			}
			if err := bundle.validate(ctx); err != nil {
				return nil, err
			}
			return out, nil
		}
	}
	byChunkID := make(map[string]*types.IndexWithScore, len(pool))
	for _, c := range pool {
		byChunkID[c.ChunkID] = c
	}
	rerankedByID := make(map[string]*types.SearchResult, len(reranked))
	revisions := make(map[string]int, len(reranked))
	primary := make([]*types.IndexWithScore, 0, len(reranked))
	for _, r := range reranked {
		c, ok := byChunkID[r.ID]
		if !ok {
			continue
		}
		scored := *c
		scored.Score = r.Score
		primary = append(primary, &scored)
		rerankedByID[r.ID] = r
		revisions[r.ID] = r.ContentRevision
	}

	enriched, err := s.processSearchResultsAtRevisions(ctx, primary, len(primary), skipEnrichment, revisions)
	if err != nil {
		return nil, err
	}
	for i, r := range enriched {
		if rr, ok := rerankedByID[r.ID]; ok && rr.ContentRevision == r.ContentRevision {
			enriched[i] = rr
		}
	}
	return enriched, nil
}
