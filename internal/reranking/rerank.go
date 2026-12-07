// Package reranking is the single rerank stage shared by the chat pipeline,
// the agent search_knowledge tool and the retrieval APIs: passage building,
// model scoring, threshold filtering with degradation, composite scoring and
// MMR selection.
package reranking

import (
	"context"
	"maps"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// DefaultThreshold is the minimum rerank score used when no configuration
	// supplies one. It matches RetrievalConfig.GetEffectiveRerankThreshold.
	DefaultThreshold = 0.2
	// DefaultFallbackMinScore is the score the best candidate needs to be kept
	// when nothing passes the threshold. Below it, returning nothing beats
	// forcing an irrelevant result on the caller.
	DefaultFallbackMinScore = 0.15

	// A threshold above degradeFloor that rejects every candidate is retried
	// at degradeFactor times itself, but never below degradeFloor.
	degradeFloor  = 0.3
	degradeFactor = 0.7

	// DefaultMaxCandidates bounds how many candidates the chat pipeline and
	// the agent tool send to the rerank model. Query expansion and
	// per-document or per-tag targets each add a full retrieval list, and
	// every candidate is a billed passage and a share of the latency.
	DefaultMaxCandidates = 200
)

// FallbackMinScore returns the score the best candidate needs to survive an
// all-rejecting threshold. When the caller explicitly scoped the search to a
// tag or document set, its best candidate is kept regardless, rather than
// letting a global threshold erase the whole authoritative scope. Model
// scores can be negative, so "regardless" is -Inf rather than 0.
func FallbackMinScore(explicitScope bool) float64 {
	if explicitScope {
		return math.Inf(-1)
	}
	return DefaultFallbackMinScore
}

// Options configures one rerank run.
type Options struct {
	// Threshold is the minimum model score a candidate needs.
	Threshold float64
	// TopK, when positive, MMR-selects at most TopK results. Otherwise every
	// candidate that passed the threshold is returned, best first.
	TopK int
	// FallbackMinScore is the score the best candidate needs to be kept when
	// nothing passes the threshold. See FallbackMinScore().
	FallbackMinScore float64
	// MaxCandidates, when positive, reranks only the MaxCandidates rows with
	// the highest retrieval score. Retrieval scores share one [0, 1] scale
	// across searches, so the cut keeps the strongest candidates of each.
	MaxCandidates int
	// DiversifyParents reserves candidate budget for distinct parent families
	// before a large parent's siblings can exhaust the model input limit.
	DiversifyParents bool
	// FAQScoreBoost, when above 1, multiplies the composite score of FAQ
	// entries, capped at 1 so scores stay on the [0, 1] scale. FAQs tied at
	// the cap are ordered by their pre-boost score. Compare absolute
	// thresholds against PreBoostScore.
	FAQScoreBoost float64
}

// Result is the outcome of a rerank run.
type Result struct {
	// Results are the returned rows, best first. They are copies carrying the
	// composite score and base_score / model_score metadata; the input rows
	// are never modified. On a model error they are the input rows unchanged.
	Results []*types.SearchResult
	// Indices[i] is the position of Results[i] in the input slice.
	Indices []int
	// Diagnostics summarises the run for API callers and logs.
	Diagnostics types.RerankDiagnostics

	// Candidates are the input rows with a non-empty passage, in input
	// order; Passages are what the model scored for them. ModelScores index
	// into Candidates. Scored are the rows that passed the threshold, with
	// composite scores, before MMR. Kept for tracing.
	Candidates  []*types.SearchResult
	Passages    []string
	ModelScores []rerank.RankResult
	Scored      []*types.SearchResult
}

// Rerank scores results against query with model and returns the rows that
// pass opts, best first. A failed model call is not an error: the result
// carries the input rows unchanged and a model_error outcome, so callers can
// degrade to the retrieval order.
func Rerank(
	ctx context.Context,
	model rerank.Reranker,
	query string,
	results []*types.SearchResult,
	opts Options,
) *Result {
	res := &Result{
		Diagnostics: types.RerankDiagnostics{
			Threshold:          opts.Threshold,
			EffectiveThreshold: opts.Threshold,
		},
	}

	keep := topByScore(results, opts.MaxCandidates)
	if opts.DiversifyParents && keep != nil {
		keep = topParentDiverseByScore(results, opts.MaxCandidates)
	}
	candidateIdx := make([]int, 0, len(results))
	var unjudged []*types.SearchResult
	var unjudgedIdx []int
	for i, r := range results {
		if r == nil || (keep != nil && !keep[i]) {
			continue
		}
		passage := ModelPassage(ctx, r)
		if strings.TrimSpace(passage) == "" {
			// An image with no caption or OCR gives the reranker nothing to
			// score. Keep a bounded number of those hits instead of dropping
			// evidence the model cannot judge.
			if unjudgeableImageHit(r) {
				unjudged = append(unjudged, r)
				unjudgedIdx = append(unjudgedIdx, i)
			}
			continue
		}
		candidateIdx = append(candidateIdx, i)
		res.Candidates = append(res.Candidates, r)
		res.Passages = append(res.Passages, passage)
	}
	res.Diagnostics.CandidateCount = len(res.Candidates)
	if len(res.Candidates) == 0 {
		res.Diagnostics.Outcome = types.RerankOutcomeNoCandidates
		appendUnjudgedImageHits(res, unjudged, unjudgedIdx)
		return res
	}
	fitPassages(ctx, res.Passages, rerank.MaxPassageRunes(model, query))

	scores, err := model.Rerank(ctx, query, res.Passages)
	if err != nil {
		logger.Warnf(ctx, "[Rerank] Model call failed, keeping retrieval order: %v", err)
		res.Diagnostics.Outcome = types.RerankOutcomeModelError
		res.Diagnostics.Error = err.Error()
		res.Results = results
		res.Indices = make([]int, len(results))
		for i := range results {
			res.Indices[i] = i
		}
		res.Diagnostics.ResultCount = len(results)
		return res
	}
	// Drop out-of-range indices once so nothing below has to re-check them.
	valid := scores[:0:0]
	for _, s := range scores {
		if s.Index >= 0 && s.Index < len(res.Candidates) {
			valid = append(valid, s)
		}
	}
	res.ModelScores = valid
	res.Diagnostics.Applied = true
	top, hasTop := bestScore(valid)
	if hasTop {
		res.Diagnostics.TopScore = top.RelevanceScore
	}

	passing, outcome, effective := applyThreshold(valid, opts)
	res.Diagnostics.Outcome = outcome
	res.Diagnostics.EffectiveThreshold = effective

	scored := make([]*types.SearchResult, 0, len(passing))
	scoredIdx := make([]int, 0, len(passing))
	for _, rr := range passing {
		scored = append(scored, scoredCopy(res.Candidates[rr.Index], rr.RelevanceScore, opts.FAQScoreBoost))
		scoredIdx = append(scoredIdx, candidateIdx[rr.Index])
	}
	order := make([]int, len(scored))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		sa, sb := scored[order[a]], scored[order[b]]
		if sa.Score != sb.Score {
			return sa.Score > sb.Score
		}
		// Boosted FAQs capped at 1 tie; keep them in relevance order.
		return PreBoostScore(sa) > PreBoostScore(sb)
	})
	res.Scored = make([]*types.SearchResult, len(order))
	sortedIdx := make([]int, len(order))
	for i, o := range order {
		res.Scored[i] = scored[o]
		sortedIdx[i] = scoredIdx[o]
	}

	picks := make([]int, len(res.Scored))
	for i := range picks {
		picks[i] = i
	}
	if opts.TopK > 0 {
		picks = SelectMMR(ctx, res.Scored, min(opts.TopK, len(res.Scored)), DefaultMMRLambda)
	}
	res.Results = make([]*types.SearchResult, 0, len(picks))
	res.Indices = make([]int, 0, len(picks))
	for _, p := range picks {
		res.Results = append(res.Results, res.Scored[p])
		res.Indices = append(res.Indices, sortedIdx[p])
	}
	appendUnjudgedImageHits(res, unjudged, unjudgedIdx)
	res.Diagnostics.ResultCount = len(res.Results)

	logger.Infof(ctx, "[Rerank] %d candidates -> %d results, outcome=%s threshold=%.3f effective=%.3f top=%.4f",
		len(res.Candidates), len(res.Results), outcome, opts.Threshold, effective, res.Diagnostics.TopScore)
	return res
}

const maxUnjudgedImageHits = 2

func unjudgeableImageHit(r *types.SearchResult) bool {
	if r == nil {
		return false
	}
	switch r.ChunkType {
	case string(types.ChunkTypeImageOCR), string(types.ChunkTypeImageCaption):
		return true
	default:
		info := strings.TrimSpace(r.ImageInfo)
		return info != "" && info != "[]" && info != "null"
	}
}

// appendUnjudgedImageHits keeps the strongest image hits that had no text
// passage, after the ranked results and outside a later top-k cut.
func appendUnjudgedImageHits(res *Result, hits []*types.SearchResult, indices []int) {
	if res == nil || len(hits) == 0 {
		return
	}
	order := make([]int, len(hits))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		return hits[order[a]].Score > hits[order[b]].Score
	})
	if len(order) > maxUnjudgedImageHits {
		order = order[:maxUnjudgedImageHits]
	}
	for _, i := range order {
		kept := hits[i]
		copied := *kept
		if kept.Metadata != nil {
			copied.Metadata = maps.Clone(kept.Metadata)
		} else {
			copied.Metadata = map[string]string{}
		}
		copied.Metadata[types.MetadataKeptBy] = types.KeptByUnjudgedImage
		res.Results = append(res.Results, &copied)
		res.Indices = append(res.Indices, indices[i])
	}
	res.Diagnostics.ResultCount = len(res.Results)
}

// topParentDiverseByScore reserves model input slots for distinct parents.
func topParentDiverseByScore(results []*types.SearchResult, limit int) map[int]bool {
	keep := make(map[int]bool)
	positions := make(map[*types.SearchResult]int, len(results))
	var rows []*types.SearchResult
	for index, row := range results {
		if row == nil {
			continue
		}
		if row.MatchType == types.MatchTypeGraph {
			keep[index] = true // Preserve the separately bounded graph allowance.
			continue
		}
		positions[row] = index
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Score > rows[j].Score })
	rows = searchutil.DiversifyParentCandidates(rows)
	for _, row := range rows[:min(len(rows), limit)] {
		keep[positions[row]] = true
	}
	return keep
}

// topByScore returns the positions of the limit highest-scoring rows, or nil
// when limit is not positive or every row fits. Ties keep the earlier row.
// Graph hits are always kept outside the limit: they carry no retrieval score
// (CompositeScore substitutes the model score) and would otherwise always be
// cut; their number is bounded where they are added.
func topByScore(results []*types.SearchResult, limit int) map[int]bool {
	if limit <= 0 || len(results) <= limit {
		return nil
	}
	keep := make(map[int]bool, limit)
	order := make([]int, 0, len(results))
	for i, r := range results {
		switch {
		case r == nil:
		case r.MatchType == types.MatchTypeGraph:
			keep[i] = true
		default:
			order = append(order, i)
		}
	}
	if len(order) <= limit {
		return nil
	}
	sort.SliceStable(order, func(a, b int) bool { return results[order[a]].Score > results[order[b]].Score })
	for _, i := range order[:limit] {
		keep[i] = true
	}
	return keep
}

// fitPassages trims passages longer than limit runes (0 = no limit). A
// passage is the title, then the chunk body, then captions, OCR text and
// generated questions, so trimming the tail drops the least essential text
// first. Vendors reject an oversized document, and the protocol layer fails
// the whole request rather than truncate it, so a single chunk with a large
// screenshot's OCR text used to cost every candidate its rerank score.
func fitPassages(ctx context.Context, passages []string, limit int) {
	if limit <= 0 {
		return
	}
	trimmed := 0
	for i, p := range passages {
		if utf8.RuneCountInString(p) > limit {
			passages[i] = string([]rune(p)[:limit])
			trimmed++
		}
	}
	if trimmed > 0 {
		logger.Infof(ctx, "[Rerank] Trimmed %d passages to the model's %d-character limit", trimmed, limit)
	}
}

// applyThreshold keeps the scores at or above opts.Threshold. When none
// pass, a threshold above degradeFloor is lowered once; when still none
// pass, the best candidate is kept if it reaches opts.FallbackMinScore.
func applyThreshold(
	scores []rerank.RankResult,
	opts Options,
) ([]rerank.RankResult, types.RerankOutcome, float64) {
	threshold := opts.Threshold
	if passing := filterScores(scores, threshold); len(passing) > 0 {
		return passing, types.RerankOutcomeOK, threshold
	}
	if threshold > degradeFloor {
		threshold = math.Max(threshold*degradeFactor, degradeFloor)
		if passing := filterScores(scores, threshold); len(passing) > 0 {
			return passing, types.RerankOutcomeThresholdDegraded, threshold
		}
	}
	if top, ok := bestScore(scores); ok && top.RelevanceScore >= opts.FallbackMinScore {
		return []rerank.RankResult{top}, types.RerankOutcomeFallbackTop1, threshold
	}
	return nil, types.RerankOutcomeAllBelowThreshold, threshold
}

func filterScores(scores []rerank.RankResult, threshold float64) []rerank.RankResult {
	var out []rerank.RankResult
	for _, s := range scores {
		if s.RelevanceScore >= threshold {
			out = append(out, s)
		}
	}
	return out
}

// bestScore returns the highest score. Providers usually return scores
// sorted, but nothing guarantees it.
func bestScore(scores []rerank.RankResult) (rerank.RankResult, bool) {
	if len(scores) == 0 {
		return rerank.RankResult{}, false
	}
	top := scores[0]
	for _, s := range scores[1:] {
		if s.RelevanceScore > top.RelevanceScore {
			top = s
		}
	}
	return top, true
}

// CompositeScoreKey is the Metadata key holding a reranked row's composite
// score before any boost (FAQ boost here, wiki or memory boosts later in the
// chat pipeline) changes Score.
const CompositeScoreKey = "composite_score"

// scoredCopy returns a copy of r whose Score is the composite of the model
// score and its retrieval score, recording both in Metadata.
func scoredCopy(r *types.SearchResult, modelScore, faqBoost float64) *types.SearchResult {
	c := *r
	c.Metadata = maps.Clone(r.Metadata)
	if c.Metadata == nil {
		c.Metadata = make(map[string]string, 3)
	}
	base := r.Score
	c.Metadata["base_score"] = strconv.FormatFloat(base, 'f', 4, 64)
	c.Metadata["model_score"] = strconv.FormatFloat(modelScore, 'f', 4, 64)
	c.Score = CompositeScore(&c, modelScore, base)
	c.Metadata[CompositeScoreKey] = strconv.FormatFloat(c.Score, 'f', 4, 64)
	if faqBoost > 1.0 && c.ChunkType == string(types.ChunkTypeFAQ) {
		c.Metadata["faq_boosted"] = "true"
		c.Metadata["faq_original_score"] = strconv.FormatFloat(c.Score, 'f', 4, 64)
		c.Score = math.Min(c.Score*faqBoost, 1.0)
	}
	return &c
}

// CompositeScore blends the rerank model score with the retrieval score and a
// source weight, clamped to [0, 1]. Graph hits carry no retrieval score (they
// come from entity lookups, not similarity search), so the model score stands
// in for it rather than a made-up constant.
func CompositeScore(r *types.SearchResult, modelScore, baseScore float64) float64 {
	sourceWeight := 1.0
	if strings.EqualFold(r.KnowledgeSource, "web_search") {
		sourceWeight = 0.95
	}
	if r.MatchType == types.MatchTypeGraph {
		baseScore = modelScore
	}
	composite := 0.6*modelScore + 0.3*baseScore + 0.1*sourceWeight
	return math.Min(math.Max(composite, 0), 1)
}

// PreBoostScore returns the score to compare against absolute thresholds such
// as the FAQ direct-answer threshold: the composite score before any boost
// when the row was reranked, and its retrieval score otherwise.
func PreBoostScore(r *types.SearchResult) float64 {
	if r == nil {
		return 0
	}
	if v, ok := r.Metadata[CompositeScoreKey]; ok {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return r.Score
}
