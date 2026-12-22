package qdrant

import (
	"context"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qdrant/go-client/qdrant"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	// keywordScrollPageSize bounds each Scroll RPC so a large match set is
	// streamed in pages instead of one oversized gRPC message (the client
	// keeps gRPC's default 4 MiB receive limit). A chunk can be configured
	// up to 10,000 characters; at 3 bytes per CJK character that is ~30 KB
	// of content per point, so 64 full payloads stay under ~2 MiB even in
	// the worst case. Pages that still exceed the receive limit are halved
	// on codes.ResourceExhausted by scrollKeywordCandidates.
	keywordScrollPageSize = uint32(64)
	// keywordCandidateCap bounds how many matches per collection are scored.
	// Qdrant's Scroll returns points in point-ID order and cannot rank them,
	// so when a term matches more points than the cap the tail is left out in
	// ID order — a documented, bounded approximation of "score every match".
	// Each candidate transfers its full payload, so the cap trades recall
	// under very common terms for bounded per-query latency and bandwidth:
	// 1,000 payloads is 16 pages at the default page size (worst-case ~30 MB
	// at the maximum chunk size, versus 10,000 candidates previously).
	keywordCandidateCap = 1000
)

// BM25 parameters (standard Okapi values).
const (
	bm25K1 = 1.2
	bm25B  = 0.75
)

// scrollKeywordCandidates fetches the points matching filter, paginating
// Scroll RPCs until the collection is exhausted or keywordCandidateCap points
// have been read. Qdrant reports the next page through NextPageOffset.
//
// If a page still exceeds the gRPC receive limit (codes.ResourceExhausted)
// despite the default page size, the page limit is halved and the same page
// is retried. The smaller limit sticks for the remaining pages of the scroll.
func (q *qdrantRepository) scrollKeywordCandidates(
	ctx context.Context, collectionName string, filter *qdrant.Filter,
) ([]*qdrant.RetrievedPoint, error) {
	var candidates []*qdrant.RetrievedPoint
	var offset *qdrant.PointId
	pageSize := keywordScrollPageSize
	for {
		limit := pageSize
		points, nextPageOffset, err := q.client.ScrollAndOffset(ctx, &qdrant.ScrollPoints{
			CollectionName: collectionName,
			Filter:         filter,
			Offset:         offset,
			Limit:          &limit,
			WithPayload:    qdrant.NewWithPayload(true),
		})
		if err != nil {
			if status.Code(err) == codes.ResourceExhausted && pageSize > 1 {
				pageSize /= 2
				continue
			}
			return nil, err
		}
		candidates = append(candidates, points...)
		if len(points) == 0 || nextPageOffset == nil || len(candidates) >= keywordCandidateCap {
			break
		}
		offset = nextPageOffset
	}
	if len(candidates) > keywordCandidateCap {
		candidates = candidates[:keywordCandidateCap]
	}
	return candidates, nil
}

// keywordFloorTf is the pseudo term frequency a scroll match is scored with
// when its content contains none of the query terms as a literal substring
// (half an occurrence).
const keywordFloorTf = 0.5

// keywordScorer scores Scroll matches against the query with a BM25 model
// computed per collection over the whole collection corpus (#7050).
//
// Qdrant's Scroll ranks by point ID and carries no relevance score, and its
// text index cannot produce BM25 scores server-side, so scoring happens
// locally. idf uses N = the collection's total point count (an unfiltered
// Count), matching the whole-index N an OpenSearch/Lucene BM25 min_score
// threshold is calibrated against and independent of the knowledge-base /
// document filter — while df counts the pool chunks containing the term, so
// idf still separates query terms by selectivity. A small knowledge base
// inside a larger collection therefore keeps corpus-scale idf instead of
// collapsing below the default threshold. tf is the case-insensitive
// substring count of the term in the chunk content —
// exact for CJK tokens, slightly loose for Latin words that occur inside
// longer words. Document length normalization uses the candidate pool's
// average length (the corpus average is not fetched); pool hits cluster
// around the queried topic, so the approximation shifts scores only mildly.
//
// Scroll matches whose content contains no query term as a literal substring
// still matched Qdrant's tokenized index — the multilingual tokenizer can
// split a punctuation-bearing query token ("3.14") or a multi-word fallback
// raw query into pieces the substring model cannot attribute — and are
// floored at a positive BM25 magnitude instead of being scored 0 and
// silently dropped by keyword_threshold.
//
// Scores stay on the raw BM25 scale (unbounded, normally above 1 for
// non-degenerate corpora), like the other keyword engines; the fusion layer
// rescales or rank-fuses them.
type keywordScorer struct {
	// terms holds the lowercased query terms to score against: the
	// tokenized query, or the word runs of the raw query when tokenization
	// produced nothing (the fallback MatchText path).
	terms []string
	// totalPoints is the number of points in the whole collection
	// (unfiltered Count), the corpus the idf term is computed over.
	totalPoints float64
}

type keywordDocStats struct {
	// tf maps query terms to their occurrence count; only terms with a
	// positive count are present.
	tf map[string]int
	// docLen is the content length in runes.
	docLen float64
}

func newKeywordScorer(queryTokens []string, rawQuery string, totalPoints float64) *keywordScorer {
	var terms []string
	if len(queryTokens) > 0 {
		terms = make([]string, 0, len(queryTokens))
		for _, token := range queryTokens {
			terms = append(terms, strings.ToLower(token))
		}
	} else {
		terms = splitRawQueryTerms(rawQuery)
	}
	return &keywordScorer{terms: terms, totalPoints: totalPoints}
}

// splitRawQueryTerms splits the fallback raw query into the terms Qdrant's
// text index indexes it as: runs of letters or digits in any script,
// lowercased and deduplicated. Punctuation and whitespace are boundaries,
// so a query like "abc-def" is scored on "abc" and "def" instead of on the
// string no chunk contains verbatim. Single-character runs are dropped like
// tokenizeQuery drops them; when nothing survives, the untouched raw query
// stays the single term so the fallback MatchText query is still scored.
func splitRawQueryTerms(rawQuery string) []string {
	var terms []string
	seen := make(map[string]bool)
	run := make([]rune, 0, 16)
	flush := func() {
		if len(run) == 0 {
			return
		}
		term := strings.ToLower(string(run))
		run = run[:0]
		if utf8.RuneCountInString(term) < 2 || seen[term] {
			return
		}
		seen[term] = true
		terms = append(terms, term)
	}
	for _, r := range rawQuery {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			run = append(run, r)
		} else {
			flush()
		}
	}
	flush()
	if len(terms) == 0 {
		return []string{strings.ToLower(strings.TrimSpace(rawQuery))}
	}
	return terms
}

// score assigns each candidate a BM25 score; the returned slice is parallel to
// points. All candidates belong to one collection, so df, document length
// statistics and the resulting scores are comparable within this pool.
func (s *keywordScorer) score(points []*qdrant.RetrievedPoint) []float64 {
	terms := s.terms
	docs := make([]keywordDocStats, len(points))
	dfs := make(map[string]int, len(terms))
	totalLen := 0.0

	for i, point := range points {
		content := strings.ToLower(point.Payload[fieldContent].GetStringValue())
		tf := make(map[string]int, len(terms))
		for _, term := range terms {
			if term == "" {
				continue
			}
			if n := strings.Count(content, term); n > 0 {
				tf[term] = n
				dfs[term]++
			}
		}
		docLen := float64(utf8.RuneCountInString(content))
		docs[i] = keywordDocStats{tf: tf, docLen: docLen}
		totalLen += docLen
	}

	avgLen := 0.0
	if len(points) > 0 {
		avgLen = totalLen / float64(len(points))
	}

	// idf is computed over the whole collection's point count (N), not the
	// candidate pool or the filtered knowledge-base scope: pool-local idf
	// collapses toward zero as the match set grows, and a KB-filtered count
	// made a small knowledge base's ordinary hits fall below the default
	// keyword_threshold (#7050). Qdrant's count can momentarily undershoot
	// the pool while points are written or deleted, so N never drops below
	// the pool size and the idf term stays well-defined.
	n := s.totalPoints
	if n < float64(len(points)) {
		n = float64(len(points))
	}

	idfs := make(map[string]float64, len(terms))
	maxIdf := 0.0
	for _, term := range terms {
		if term == "" {
			continue
		}
		idf := math.Log(1 + (n-float64(dfs[term])+0.5)/(float64(dfs[term])+0.5))
		idfs[term] = idf
		if idf > maxIdf {
			maxIdf = idf
		}
	}

	// A scroll match whose content contains no query term as a literal
	// substring still matched Qdrant's tokenized index: the tokenizer can
	// split a punctuation-bearing token ("3.14") or a multi-word fallback
	// raw query into pieces the substring model cannot attribute. Such
	// candidates are floored at the BM25 value of half an occurrence of the
	// rarest query term at average length instead of being scored 0 —
	// positive, so keyword_threshold cannot silently discard a match Qdrant
	// vouched for, and below a full occurrence of the same term, so
	// verifiable hits keep their ranking edge.
	floor := 0.0
	if maxIdf > 0 {
		floor = maxIdf * keywordFloorTf * (bm25K1 + 1) /
			(keywordFloorTf + bm25K1)
	}

	scores := make([]float64, len(points))
	for i, doc := range docs {
		score := 0.0
		for term, tf := range doc.tf {
			lengthRatio := doc.docLen
			if avgLen > 0 {
				lengthRatio = doc.docLen / avgLen
			}
			score += idfs[term] * float64(tf) * (bm25K1 + 1) /
				(float64(tf) + bm25K1*(1-bm25B+bm25B*lengthRatio))
		}
		if len(doc.tf) == 0 && floor > 0 {
			score = floor
		}
		scores[i] = score
	}
	return scores
}
