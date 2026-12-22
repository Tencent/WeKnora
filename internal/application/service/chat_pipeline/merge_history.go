package chatpipeline

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
)

// filterHistoryResults retrieves history references and filters them by
// the current retrieval scope and by how much of the current query they
// cover. Only references that fall inside the scope of this turn's search
// targets (whole knowledge base, explicitly selected documents, or the
// tag-resolved document list) are eligible, so references carried over from
// an earlier turn with a wider scope never leak into a narrowed turn. On
// top of that, only references whose token overlap with the query reaches
// a threshold are kept, and their scores are discounted to reflect that
// they were not directly retrieved for the current query. Results already
// present in currentResults (by chunk ID) are excluded.
//
// Overlap is measured against the smaller token set (in practice the query).
// Jaccard divided by the union, so a query of about 8 terms against a chunk of
// a few hundred never passed 0.05 and the 0.15 threshold kept nothing.
func filterHistoryResults(
	ctx context.Context,
	chatManage *types.ChatManage,
	currentResults []*types.SearchResult,
) []*types.SearchResult {
	const (
		// minSimilarity is the minimum share of query terms (overlap
		// coefficient) a history chunk must contain to be injected.
		minSimilarity = 0.3
		// historyScoreDiscount reduces the original score of history results
		// to rank them below freshly-retrieved results of similar relevance.
		historyScoreDiscount = 0.6
		// maxHistoryResults caps the number of history results injected to
		// avoid overwhelming the context with stale references.
		maxHistoryResults = 3
	)

	raw := getSearchResultFromHistory(chatManage)
	if len(raw) == 0 {
		return nil
	}

	// Drop references that fall outside the current turn's retrieval scope.
	// History belongs to whatever scope was active when it was produced; the
	// scope of this turn decides what may re-enter the evidence. Web search
	// results are not tied to a knowledge scope, so they stay eligible while
	// web search is still enabled for this turn.
	scope := DeriveKnowledgeScope(chatManage.SearchTargets)

	// Build a set of chunk IDs already in current results for fast dedup
	existingIDs := make(map[string]struct{}, len(currentResults))
	for _, r := range currentResults {
		existingIDs[r.ID] = struct{}{}
	}

	// Use RewriteQuery if available (it's the cleaned-up retrieval query),
	// otherwise fall back to the original query.
	query := chatManage.RewriteQuery
	if query == "" {
		query = chatManage.Query
	}
	queryTokens := searchutil.TokenizeSimple(query)

	var filtered []*types.SearchResult
	for _, r := range raw {
		if _, exists := existingIDs[r.ID]; exists {
			continue
		}
		isWebReference := chatManage.WebSearchEnabled && isPipelineWebReference(r)
		if !isWebReference && !scope.Allows(r.KnowledgeBaseID, r.KnowledgeID) {
			pipelineInfo(ctx, "Merge", "history_filter_out_of_scope", map[string]interface{}{
				"chunk_id":          r.ID,
				"knowledge_id":      r.KnowledgeID,
				"knowledge_base_id": r.KnowledgeBaseID,
			})
			continue
		}
		contentTokens := searchutil.TokenizeSimple(r.Content)
		sim := searchutil.TokenOverlapRatio(queryTokens, contentTokens)
		if sim < minSimilarity {
			pipelineInfo(ctx, "Merge", "history_filter_drop", map[string]interface{}{
				"chunk_id":   r.ID,
				"similarity": sim,
			})
			continue
		}
		r.MatchType = types.MatchTypeHistory
		r.Score = r.Score * historyScoreDiscount
		if r.Metadata == nil {
			r.Metadata = make(map[string]string)
		}
		r.Metadata["history_similarity"] = strings.TrimRight(strings.TrimRight(
			fmt.Sprintf("%.4f", sim), "0"), ".")
		filtered = append(filtered, r)

		pipelineInfo(ctx, "Merge", "history_filter_keep", map[string]interface{}{
			"chunk_id":   r.ID,
			"similarity": sim,
			"new_score":  r.Score,
		})

		if len(filtered) >= maxHistoryResults {
			break
		}
	}
	return filtered
}
