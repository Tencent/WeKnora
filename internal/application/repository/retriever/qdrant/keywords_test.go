package qdrant

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/qdrant/go-client/qdrant"
)

// uuidWithPrefix builds a chunk UUID whose textual prefix controls its point-ID
// sort position, so fakes can hand out scroll pages in ascending point-ID order
// the way a real Qdrant does.
func uuidWithPrefix(prefix string) string {
	return fmt.Sprintf("%s0000-0000-0000-0000-000000000000", prefix)
}

// keywordPoint builds a RetrievedPoint whose content repeats term count times,
// padded with filler runes to a fixed length so BM25 scores are driven by the
// occurrence count alone.
func keywordPoint(id string, term string, count, totalRunes int) *qdrant.RetrievedPoint {
	content := strings.Repeat(term, count) + strings.Repeat("零", totalRunes-2*count)
	return keywordHitPoint(id, content)
}

// relevanceRankTestPoints returns three chunks in ascending point-ID order that
// mention 信息 1, 3 and 2 times respectively, with lengths that keep the tf
// ordering intact under BM25 length normalization.
func relevanceRankTestPoints() []*qdrant.RetrievedPoint {
	return []*qdrant.RetrievedPoint{
		keywordPoint(uuidWithPrefix("aa"), "信息", 1, 20),
		keywordPoint(uuidWithPrefix("bb"), "信息", 3, 12),
		keywordPoint(uuidWithPrefix("cc"), "信息", 2, 16),
	}
}

func runKeywordsRetrieve(t *testing.T, params types.RetrieveParams,
	scroll func(*qdrant.ScrollPoints) ([]*qdrant.RetrievedPoint, *qdrant.PointId, error),
) []*types.RetrieveResult {
	t.Helper()
	harness := newKeywordsTestHarness(t, []string{"vectors_1024"}, scroll)
	results, err := harness.repo.KeywordsRetrieve(context.Background(), params)
	if err != nil {
		t.Fatalf("KeywordsRetrieve failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected one result set, got %d", len(results))
	}
	return results
}

// Before the fix every keyword hit carried the constant 1.0, so the caller saw
// hits in point-ID order. The BM25 score must now order hits by relevance
// within the collection pool, and equal scores must fall back to the chunk ID
// instead of storage order (#7050).
func TestKeywordsRetrieveRanksByRelevanceInsteadOfPointID(t *testing.T) {
	params := keywordsRetrieveParams()
	params.Query = "信息"
	params.TopK = 10

	points := relevanceRankTestPoints()
	slices.Reverse(points) // hand out pages in point-ID order, not relevance order

	results := runKeywordsRetrieve(t, params,
		func(*qdrant.ScrollPoints) ([]*qdrant.RetrievedPoint, *qdrant.PointId, error) {
			return points, nil, nil
		},
	)
	hits := results[0].Results

	if len(hits) != 3 {
		t.Fatalf("expected all three hits, got %d", len(hits))
	}
	for i, hit := range hits {
		if hit.Score <= 0 {
			t.Fatalf("hit %d (%s) carries a non-positive score %f; every scroll match must score above zero",
				i, hit.ChunkID, hit.Score)
		}
		if i > 0 && hits[i-1].Score <= hit.Score {
			t.Fatalf("scores not strictly descending: hit %d (%f) does not beat hit %d (%f)",
				i-1, hits[i-1].Score, i, hit.Score)
		}
	}
	// bb has the most occurrences in the shortest chunk; aa the fewest in the
	// longest chunk. Point-ID order would be aa, bb, cc.
	wantOrder := []string{
		uuidWithPrefix("bb"),
		uuidWithPrefix("cc"),
		uuidWithPrefix("aa"),
	}
	gotOrder := make([]string, len(hits))
	for i, hit := range hits {
		gotOrder[i] = hit.ChunkID
	}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("relevance order = %v, want %v", gotOrder, wantOrder)
	}
}

// Tied scores must be broken by chunk ID so the order is deterministic
// regardless of the order Qdrant streamed the points in.
func TestKeywordsRetrieveBreaksScoreTiesByChunkID(t *testing.T) {
	params := keywordsRetrieveParams()
	params.Query = "信息"
	params.TopK = 10

	// Identical content, therefore identical scores; returned in descending
	// point-ID order.
	points := []*qdrant.RetrievedPoint{
		keywordPoint(uuidWithPrefix("dd"), "信息", 1, 8),
		keywordPoint(uuidWithPrefix("bb"), "信息", 1, 8),
		keywordPoint(uuidWithPrefix("ff"), "信息", 1, 8),
	}

	results := runKeywordsRetrieve(t, params,
		func(*qdrant.ScrollPoints) ([]*qdrant.RetrievedPoint, *qdrant.PointId, error) {
			return points, nil, nil
		},
	)
	hits := results[0].Results

	wantOrder := []string{
		uuidWithPrefix("bb"),
		uuidWithPrefix("dd"),
		uuidWithPrefix("ff"),
	}
	gotOrder := make([]string, len(hits))
	for i, hit := range hits {
		gotOrder[i] = hit.ChunkID
	}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("tie-break order = %v, want ascending chunk IDs %v", gotOrder, wantOrder)
	}
}

// The TopK cut must keep the best-scoring hits, not the first ones in
// point-ID order; before the fix a term matching more chunks than TopK
// returned an arbitrary ID-ordered prefix (#7050).
func TestKeywordsRetrieveKeepsBestScoresWithinTopK(t *testing.T) {
	params := keywordsRetrieveParams()
	params.Query = "发票"
	params.TopK = 2

	// Equal-length contents with 4/3/2/1 occurrences, returned in ascending
	// point-ID order so the old code would have kept the 4 and 3... make the
	// strongest hits come LAST to prove sorting happens before the cut.
	points := []*qdrant.RetrievedPoint{
		keywordPoint(uuidWithPrefix("aa"), "发票", 1, 8),
		keywordPoint(uuidWithPrefix("bb"), "发票", 2, 8),
		keywordPoint(uuidWithPrefix("cc"), "发票", 3, 8),
		keywordPoint(uuidWithPrefix("dd"), "发票", 4, 8),
	}

	results := runKeywordsRetrieve(t, params,
		func(*qdrant.ScrollPoints) ([]*qdrant.RetrievedPoint, *qdrant.PointId, error) {
			return points, nil, nil
		},
	)
	hits := results[0].Results

	if len(hits) != 2 {
		t.Fatalf("expected TopK=2 hits, got %d", len(hits))
	}
	if hits[0].ChunkID != uuidWithPrefix("dd") || hits[1].ChunkID != uuidWithPrefix("cc") {
		t.Fatalf("TopK cut kept %v and %v, want the two highest-scoring chunks dd and cc",
			hits[0].ChunkID, hits[1].ChunkID)
	}
}

// keyword_threshold must filter on the emitted relevance score. A first probe
// run records each hit's score; the threshold is then placed between the
// weakest hit and its neighbour to pin the filtering contract on the same
// scale the engine emits (#7050).
func TestKeywordsRetrieveAppliesKeywordThreshold(t *testing.T) {
	params := keywordsRetrieveParams()
	params.Query = "发票"
	params.TopK = 10

	points := []*qdrant.RetrievedPoint{
		keywordPoint(uuidWithPrefix("aa"), "发票", 1, 8),
		keywordPoint(uuidWithPrefix("bb"), "发票", 2, 8),
		keywordPoint(uuidWithPrefix("cc"), "发票", 3, 8),
	}

	probe := runKeywordsRetrieve(t, params,
		func(*qdrant.ScrollPoints) ([]*qdrant.RetrievedPoint, *qdrant.PointId, error) {
			return points, nil, nil
		},
	)
	hits := probe[0].Results
	if len(hits) != 3 {
		t.Fatalf("expected three hits without a threshold, got %d", len(hits))
	}
	// Descending by score: cc (3 hits) > bb (2) > aa (1).
	if hits[2].ChunkID != uuidWithPrefix("aa") || hits[0].ChunkID != uuidWithPrefix("cc") {
		t.Fatalf("unexpected probe order: %v, %v, %v", hits[0].ChunkID, hits[1].ChunkID, hits[2].ChunkID)
	}
	weakScore, keptScore := hits[2].Score, hits[1].Score
	if weakScore <= 0 || weakScore >= keptScore {
		t.Fatalf("probe scores do not separate: weak=%f kept=%f", weakScore, keptScore)
	}

	params.Threshold = weakScore + (keptScore-weakScore)/2
	filtered := runKeywordsRetrieve(t, params,
		func(*qdrant.ScrollPoints) ([]*qdrant.RetrievedPoint, *qdrant.PointId, error) {
			return points, nil, nil
		},
	)
	if len(filtered[0].Results) != 2 {
		t.Fatalf("threshold %f must drop the weakest hit, kept %d results",
			params.Threshold, len(filtered[0].Results))
	}
	for _, hit := range filtered[0].Results {
		if hit.Score < params.Threshold {
			t.Fatalf("hit %s scored %f below the threshold %f but survived", hit.ChunkID, hit.Score, params.Threshold)
		}
	}
}

// A match set larger than one scroll page must still be scored as a whole:
// pagination continues from NextPageOffset until the collection is exhausted.
func TestKeywordsRetrieveScrollsAllPages(t *testing.T) {
	params := keywordsRetrieveParams()
	params.Query = "信息"
	params.TopK = 10

	pageOne := []*qdrant.RetrievedPoint{
		keywordPoint(uuidWithPrefix("aa"), "信息", 1, 8),
		keywordPoint(uuidWithPrefix("bb"), "信息", 1, 8),
	}
	pageTwo := []*qdrant.RetrievedPoint{
		keywordPoint(uuidWithPrefix("cc"), "信息", 2, 8),
	}
	nextOffset := &qdrant.PointId{PointIdOptions: &qdrant.PointId_Uuid{Uuid: uuidWithPrefix("cc")}}

	var pageOffsets []*qdrant.PointId
	var pageLimits []uint32
	results := runKeywordsRetrieve(t, params,
		func(request *qdrant.ScrollPoints) ([]*qdrant.RetrievedPoint, *qdrant.PointId, error) {
			pageOffsets = append(pageOffsets, request.GetOffset())
			pageLimits = append(pageLimits, request.GetLimit())
			if request.GetOffset() == nil {
				return pageOne, nextOffset, nil
			}
			return pageTwo, nil, nil
		},
	)
	hits := results[0].Results

	if len(hits) != 3 {
		t.Fatalf("expected hits from both pages, got %d", len(hits))
	}
	if len(pageOffsets) != 2 {
		t.Fatalf("expected two scroll pages, got %d", len(pageOffsets))
	}
	if pageOffsets[0] != nil {
		t.Fatal("the first scroll must not carry an offset")
	}
	if pageOffsets[1].GetUuid() != nextOffset.GetUuid() {
		t.Fatalf("second page offset = %v, want %v", pageOffsets[1].GetUuid(), nextOffset.GetUuid())
	}
	if pageLimits[0] != keywordScrollPageSize || pageLimits[1] != keywordScrollPageSize {
		t.Fatalf("scroll page limits = %v, want the bounded page size %d each",
			pageLimits, keywordScrollPageSize)
	}
	// The page-two hit has more occurrences, so it must outrank both page-one
	// hits regardless of its later point-ID position.
	if hits[0].ChunkID != uuidWithPrefix("cc") {
		t.Fatalf("page-two hit %s must rank first, got %s", uuidWithPrefix("cc"), hits[0].ChunkID)
	}
}

// The candidate cap stops the pagination loop: with an inexhaustible match
// set, scoring must stop at keywordCandidateCap points instead of scrolling
// forever.
func TestKeywordsRetrieveCapsScrolledCandidates(t *testing.T) {
	params := keywordsRetrieveParams()
	params.Query = "信息"
	params.TopK = 10

	scrolls := 0
	harness := newKeywordsTestHarness(t, []string{"vectors_1024"},
		func(_ *qdrant.ScrollPoints) ([]*qdrant.RetrievedPoint, *qdrant.PointId, error) {
			scrolls++
			page := make([]*qdrant.RetrievedPoint, 0, keywordScrollPageSize)
			for i := 0; i < int(keywordScrollPageSize); i++ {
				page = append(page,
					keywordPoint(fmt.Sprintf("%032d", scrolls*int(keywordScrollPageSize)+i), "信息", 1, 8))
			}
			next := &qdrant.PointId{
				PointIdOptions: &qdrant.PointId_Num{Num: uint64(scrolls * int(keywordScrollPageSize))},
			}
			return page, next, nil
		})
	results, err := harness.repo.KeywordsRetrieve(context.Background(), params)
	if err != nil {
		t.Fatalf("KeywordsRetrieve failed: %v", err)
	}

	expectedPages := (keywordCandidateCap + int(keywordScrollPageSize) - 1) / int(keywordScrollPageSize)
	if scrolls != expectedPages {
		t.Fatalf("scroll calls = %d, want %d (cap %d / page size %d)",
			scrolls, expectedPages, keywordCandidateCap, keywordScrollPageSize)
	}
	if got := len(results[0].Results); got != params.TopK {
		t.Fatalf("result count = %d, want TopK=%d", got, params.TopK)
	}
}

// The raw query takes over when tokenization yields nothing; the score must
// still be computed on that term instead of falling back to the constant 1.0
// (#7050).
func TestKeywordsRetrieveScoresRawQueryFallback(t *testing.T) {
	params := keywordsRetrieveParams()
	params.Query = "信" // single rune: dropped by tokenizeQuery on both tokenizer builds
	params.TopK = 10

	var sawRawQueryMustCondition bool
	results := runKeywordsRetrieve(t, params,
		func(request *qdrant.ScrollPoints) ([]*qdrant.RetrievedPoint, *qdrant.PointId, error) {
			for _, condition := range request.GetFilter().GetMust() {
				field := condition.GetField()
				if field.GetKey() == fieldContent && field.GetMatch().GetText() == params.Query {
					sawRawQueryMustCondition = true
				}
			}
			return []*qdrant.RetrievedPoint{
				keywordPoint(uuidWithPrefix("aa"), "信用与信息", 1, 10),
			}, nil, nil
		},
	)
	hits := results[0].Results

	if !sawRawQueryMustCondition {
		t.Fatal("the raw query must be matched against the content field when tokenization yields nothing")
	}
	if len(hits) != 1 {
		t.Fatalf("expected the fallback match, got %d hits", len(hits))
	}
	if hits[0].Score <= 0 {
		t.Fatalf("fallback match scored %f; it must carry a real relevance score", hits[0].Score)
	}
}

// Unit pins for the local BM25 model: matched terms score above zero, more
// occurrences and more selective terms score higher, unmatched terms
// contribute nothing, and scroll matches with no locally-countable term
// occurrence are floored at a positive BM25 magnitude instead of zero (#7050).
func TestKeywordScorerProperties(t *testing.T) {
	// Corpus of 40 scoped points; the pool below carries the df counts.
	const corpus = 40
	points := []*qdrant.RetrievedPoint{
		keywordPoint(uuidWithPrefix("aa"), "发票抬头", 1, 8),
		keywordPoint(uuidWithPrefix("bb"), "发票", 2, 8),
		keywordPoint(uuidWithPrefix("cc"), "发票或合同", 1, 8),
	}

	// Query with two tokens: 发票 appears in every chunk, 抬头 only in aa.
	scores := newKeywordScorer([]string{"发票", "抬头"}, "", corpus).score(points)

	for i, score := range scores {
		if score <= 0 {
			t.Fatalf("chunk %d scored %f; every scroll match contains at least one query term", i, score)
		}
	}
	if scores[1] <= scores[2] {
		t.Fatalf("chunk with two occurrences (%f) must outrank the single-occurrence chunk (%f)",
			scores[1], scores[2])
	}
	if scores[0] <= scores[2] {
		t.Fatalf("chunk holding the selective term 抬头 (%f) must outrank the equally rare single 发票 hit (%f)",
			scores[0], scores[2])
	}

	// A scroll match containing none of the query terms as a literal
	// substring still matched Qdrant's tokenized index, so it is floored at
	// a positive BM25 magnitude — never at 0, which keyword_threshold would
	// silently drop (#7050).
	unmatched := newKeywordScorer([]string{"不存在"}, "", corpus).score(points[:1])
	if unmatched[0] <= 0 {
		t.Fatalf("unmatched content scored %f; floored scroll matches must stay positive", unmatched[0])
	}
	if unmatched[0] >= scores[0] {
		t.Fatalf("floored candidate (%f) must not outrank the verifiable 抬头 hit (%f)",
			unmatched[0], scores[0])
	}

	// The floor scales with the rarest term's idf, so a punctuation-bearing
	// token Qdrant split into pieces ("3.14" -> "3"/"14") still scores:
	// a chunk containing the verbatim string scores on its tf, a chunk that
	// matched on a piece alone gets the floor.
	punct := newKeywordScorer([]string{"3.14"}, "", corpus).score([]*qdrant.RetrievedPoint{
		keywordHitPoint(uuidWithPrefix("dd"), "圆周率三点一四"),
		keywordHitPoint(uuidWithPrefix("ee"), "圆周率3.14记法"),
	})
	if punct[0] <= 0 || punct[0] >= punct[1] {
		t.Fatalf("punctuation token: floored hit %f must be positive and below the verbatim hit %f",
			punct[0], punct[1])
	}

	// The raw query takes over when tokenization yields nothing.
	fallback := newKeywordScorer(nil, "发票", corpus).score(points[:1])
	if fallback[0] <= 0 {
		t.Fatalf("raw-query fallback scored %f, want a positive score", fallback[0])
	}
}

// splitRawQueryTerms must mirror Qdrant's word boundaries: punctuation and
// whitespace split terms, single-character runs are dropped, and a query
// with nothing left keeps the untouched raw query as its single term.
func TestSplitRawQueryTerms(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"punctuation and spaces split", "abc-def ghi", []string{"abc", "def", "ghi"}},
		{"single runs collapse to raw query", "a b c", []string{"a b c"}},
		{"mixed runs keep 2+ runes", "a.bc", []string{"bc"}},
		{"cjk runs stay whole", "发票抬头", []string{"发票抬头"}},
		{"empty query", "  ", []string{""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := splitRawQueryTerms(tt.in)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("splitRawQueryTerms(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// Default-threshold regression for the corpus-wide idf scale (#7050 rework):
// 30 scoped points with 10 single-occurrence hits — the shape whose pool-local
// idf collapsed below every default keyword_threshold and emptied recall.
// Scores now land at corpus-BM25 magnitude (≈1.48 for the average-length
// hits), so the session default 0.3 keeps every hit and the search-tool
// default 0.5 still keeps all but the deliberately over-long weakest one.
func TestKeywordsRetrieveDefaultThresholdKeepsRegularHits(t *testing.T) {
	params := keywordsRetrieveParams()
	params.Query = "信息"    // single token after tokenizeQuery
	params.Threshold = 0.3 // session default keyword_threshold
	params.TopK = 10

	var countFilters []*qdrant.Filter
	newHarness := func(t *testing.T) *keywordsTestHarness {
		t.Helper()
		harness := newKeywordsTestHarness(t, []string{"vectors_1024"},
			func(*qdrant.ScrollPoints) ([]*qdrant.RetrievedPoint, *qdrant.PointId, error) {
				points := make([]*qdrant.RetrievedPoint, 0, 10)
				// tf=1 everywhere; the last chunk is padded far beyond the
				// pool's average length so only it sinks below the 0.5
				// tool default while staying above the 0.3 session default.
				prefixes := []string{"aa", "bb", "cc", "dd", "ee", "ff", "gg", "hh", "ii", "jj"}
				lengths := []int{20, 20, 20, 20, 20, 20, 20, 20, 10, 120}
				for i, length := range lengths {
					points = append(points,
						keywordPoint(uuidWithPrefix(prefixes[i]), "信息", 1, length))
				}
				return points, nil, nil
			},
		)
		harness.count = func(request *qdrant.CountPoints) (uint64, error) {
			// N must be the base-filter scope, not the candidate set: the
			// count request may not carry the text-match conditions.
			filter := request.GetFilter()
			if len(filter.GetShould()) > 0 {
				t.Errorf("count filter must not carry text-match should conditions, got %d", len(filter.GetShould()))
			}
			for _, cond := range filter.GetMust() {
				if cond.GetField().GetKey() == fieldContent {
					t.Errorf("count filter must not match the content field, got %v", cond.GetField().GetKey())
				}
			}
			countFilters = append(countFilters, request.GetFilter())
			return 30, nil
		}
		return harness
	}

	harness := newHarness(t)
	results, err := harness.repo.KeywordsRetrieve(context.Background(), params)
	if err != nil {
		t.Fatalf("KeywordsRetrieve failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected one result set, got %d", len(results))
	}
	if len(countFilters) != 1 {
		t.Fatalf("expected exactly one scoped Count per collection, got %d", len(countFilters))
	}
	if len(countFilters[0].GetMust()) == 0 {
		t.Fatal("count filter must carry the base filter conditions")
	}

	hits := results[0].Results
	if len(hits) != 10 {
		t.Fatalf("keyword_threshold 0.3 kept %d of 10 hits; regular hits must not be emptied", len(hits))
	}
	if hits[0].ChunkID != uuidWithPrefix("ii") {
		t.Fatalf("strongest hit must be the shortest chunk ii, got %s", hits[0].ChunkID)
	}
	for i := 1; i < len(hits); i++ {
		if hits[i-1].Score < hits[i].Score {
			t.Fatalf("scores not descending: hit %d (%f) below hit %d (%f)", i-1, hits[i-1].Score, i, hits[i].Score)
		}
	}
	if hits[len(hits)-1].Score < params.Threshold {
		t.Fatalf("weakest hit %f below the threshold %f but survived", hits[len(hits)-1].Score, params.Threshold)
	}

	// The 0.5 search-tool default must keep the regular hits and still
	// filter the one deliberately weak hit.
	params.Threshold = 0.5
	harness = newHarness(t)
	results, err = harness.repo.KeywordsRetrieve(context.Background(), params)
	if err != nil {
		t.Fatalf("KeywordsRetrieve failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected one result set, got %d", len(results))
	}
	hits = results[0].Results
	if len(hits) != 9 {
		t.Fatalf("keyword_threshold 0.5 kept %d hits, want the 9 regular ones", len(hits))
	}
	for _, hit := range hits {
		if hit.ChunkID == uuidWithPrefix("jj") {
			t.Fatalf("weak padded hit jj scored %f but survived threshold 0.5", hit.Score)
		}
		if hit.Score < 0.5 {
			t.Fatalf("hit %s scored %f below threshold 0.5 but survived", hit.ChunkID, hit.Score)
		}
	}
}

// A scroll match Qdrant vouched for but the local substring model cannot
// attribute (multi-word fallback raw query, punctuation-split tokens) must be
// floored at a positive BM25 magnitude and survive the default threshold
// instead of being scored 0 and silently dropped (#7050 rework).
func TestKeywordsRetrieveFloorsRawQueryFallbackMatches(t *testing.T) {
	params := keywordsRetrieveParams()
	params.Query = "a b c" // every token a single rune: fallback raw query
	params.Threshold = 0.3 // session default
	params.TopK = 10

	harness := newKeywordsTestHarness(t, []string{"vectors_1024"},
		func(*qdrant.ScrollPoints) ([]*qdrant.RetrievedPoint, *qdrant.PointId, error) {
			return []*qdrant.RetrievedPoint{
				// Contains the raw query verbatim: scores on tf.
				keywordHitPoint(uuidWithPrefix("bb"), "a b c 原文"),
				// Matched by Qdrant's own tokenization but holds no verbatim
				// "a b c": floored, never zero.
				keywordHitPoint(uuidWithPrefix("aa"), "alpha beta gamma"),
			}, nil, nil
		},
	)
	harness.count = func(*qdrant.CountPoints) (uint64, error) { return 30, nil }

	results, err := harness.repo.KeywordsRetrieve(context.Background(), params)
	if err != nil {
		t.Fatalf("KeywordsRetrieve failed: %v", err)
	}
	hits := results[0].Results
	if len(hits) != 2 {
		t.Fatalf("both matches must survive the default threshold, got %d hits", len(hits))
	}
	if hits[0].ChunkID != uuidWithPrefix("bb") || hits[1].ChunkID != uuidWithPrefix("aa") {
		t.Fatalf("verbatim hit bb must outrank the floored hit aa, got %s, %s", hits[0].ChunkID, hits[1].ChunkID)
	}
	if hits[0].Score <= hits[1].Score {
		t.Fatalf("floored score %f must stay below the verbatim hit %f", hits[1].Score, hits[0].Score)
	}
	if hits[1].Score <= 0 || hits[1].Score < params.Threshold {
		t.Fatalf("floored hit scored %f; it must be positive and above the %f threshold",
			hits[1].Score, params.Threshold)
	}
}

// A Count failure must fail the collection exactly like a Scroll failure:
// one healthy collection keeps the batch alive with the failure carried on
// the result set, all-Count-failure surfaces as an error (#3835 semantics).
func TestKeywordsRetrieveTreatsCountFailureAsCollectionFailure(t *testing.T) {
	logs := captureLogs(t)
	newHarness := func(t *testing.T, failCollection string) *keywordsTestHarness {
		t.Helper()
		harness := newKeywordsTestHarness(t, []string{"vectors_1024", "vectors_1536"},
			func(*qdrant.ScrollPoints) ([]*qdrant.RetrievedPoint, *qdrant.PointId, error) {
				return []*qdrant.RetrievedPoint{keywordHitPoint("chunk-1", "invoice total 42")}, nil, nil
			},
		)
		harness.count = func(request *qdrant.CountPoints) (uint64, error) {
			if request.GetCollectionName() == failCollection {
				return 0, errKeywordCount
			}
			return 30, nil
		}
		return harness
	}

	// Partial failure: the surviving collection's results carry the failure.
	harness := newHarness(t, "vectors_1024")
	results, err := harness.repo.KeywordsRetrieve(context.Background(), keywordsRetrieveParams())
	if err != nil {
		t.Fatalf("a partially failed batch must not fail the caller, got %v", err)
	}
	if len(results) != 1 || results[0].Error == nil || !errors.Is(results[0].Error, errKeywordCount) {
		t.Fatalf("partial count failure must mark the result set, got error %v", results[0].Error)
	}

	// Total failure: the batch errors instead of reading as a zero-hit search.
	harness = newHarness(t, "vectors_1024")
	harness.count = func(*qdrant.CountPoints) (uint64, error) { return 0, errKeywordCount }
	results, err = harness.repo.KeywordsRetrieve(context.Background(), keywordsRetrieveParams())
	if !errors.Is(err, errKeywordCount) {
		t.Fatalf("all-collections count failure must surface as an error, got %v", err)
	}
	if results != nil {
		t.Fatalf("no result set may accompany the error, got %d sets", len(results))
	}
	if !strings.Contains(err.Error(), "all 2 matched collections") {
		t.Fatalf("error must state how many collections failed, got %q", err.Error())
	}
	if strings.Contains(logs.String(), "No keyword matches found") {
		t.Fatal("a failed batch must not be logged as a search that found no matches")
	}
}
