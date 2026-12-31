package chatpipeline

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rangeText returns deterministic text of exactly n runes so fixtures satisfy
// the splitter invariant runeLen(Content) == EndAt-StartAt.
func rangeText(seed rune, n int) string {
	return strings.Repeat(string(seed), n)
}

// trustedResult builds a SearchResult whose coordinates are trustworthy
// (unedited, valid range, splitter-consistent length).
func trustedResult(id string, index, start, end int, content string) *types.SearchResult {
	return &types.SearchResult{
		ID: id, ChunkIndex: index, StartAt: start, EndAt: end, Content: content, Score: 1.0,
	}
}

// mergeGrouped runs the merge stage as the pipeline does: group by knowledge
// and chunk type, then merge sequential bodies. Observable behavior only.
func mergeGrouped(chunks []*types.SearchResult) []*types.SearchResult {
	return (&PluginMerge{}).groupAndMergeCurrentContent(context.Background(), chunks)
}

// All fixtures below share KnowledgeID "doc", ChunkType "text" and Score 1.0,
// so results form a single group and the deterministic post-merge sort keeps
// their relative order by ChunkIndex.
func docChunks(chunks ...*types.SearchResult) []*types.SearchResult {
	for _, c := range chunks {
		c.KnowledgeID = "doc"
		c.ChunkType = "text"
	}
	return chunks
}

func TestGroupAndMerge_TrustedOverlapTrimsAndExtendsRange(t *testing.T) {
	// 20-rune real overlap between two trusted chunks: the merged body must
	// contain the overlap exactly once and extend the result range.
	first := trustedResult("c1", 1, 0, 100, rangeText('a', 80)+rangeText('b', 20))
	second := trustedResult("c2", 2, 80, 200, rangeText('b', 20)+rangeText('c', 100))

	results := mergeGrouped(docChunks(first, second))

	require.Len(t, results, 1)
	assert.Equal(t, rangeText('a', 80)+rangeText('b', 20)+rangeText('c', 100), results[0].Content)
	assert.Equal(t, 200, results[0].EndAt, "merged range must extend to the second chunk")
	assert.ElementsMatch(t, []string{"c2"}, results[0].SubChunkID)
}

func TestGroupAndMerge_TrustedOverlapBeyondTextSearchWindow(t *testing.T) {
	// A real overlap wider than the text matcher's 400-rune window: the position
	// path knows the exact amount, so the overlap must not survive twice.
	overlap := rangeText('o', 500)
	first := trustedResult("c1", 1, 0, 1000, rangeText('a', 500)+overlap)
	second := trustedResult("c2", 2, 500, 1500, overlap+rangeText('b', 500))

	results := mergeGrouped(docChunks(first, second))

	require.Len(t, results, 1)
	assert.Equal(t, rangeText('a', 500)+overlap+rangeText('b', 500), results[0].Content)
	assert.Equal(t, 1500, results[0].EndAt)
}

func TestGroupAndMerge_TrustedAdjacentRepeatedTextKeepsEveryRow(t *testing.T) {
	// Adjacent trusted chunks (positional overlap 0) made of one repeating row:
	// searching for the longest suffix match would mistake the repetition for an
	// overlap and drop rows, so the exact-overlap path must concatenate verbatim.
	row := "| cell | cell |\n"
	firstBody := rangeText('x', 100) + strings.Repeat(row, 2)
	secondBody := strings.Repeat(row, 3) + rangeText('y', 60)
	first := trustedResult("c1", 1, 0, runeLen(firstBody), firstBody)
	second := trustedResult("c2", 2, runeLen(firstBody), runeLen(firstBody)+runeLen(secondBody), secondBody)

	results := mergeGrouped(docChunks(first, second))

	require.Len(t, results, 1)
	assert.Equal(t, firstBody+secondBody, results[0].Content)
	assert.Equal(t, 5, strings.Count(results[0].Content, row), "no repeated row may be dropped")
}

func TestGroupAndMerge_TrustedOverlapTextMismatchFallsBackToTextMatch(t *testing.T) {
	// Length invariant holds but the bodies disagree inside the overlap window
	// (HTML entities, synthetic headers): the exact path must refuse and the text
	// fallback must keep both bodies rather than trim on coordinates.
	first := trustedResult("c1", 1, 0, 100, rangeText('a', 80)+rangeText('b', 20))
	second := trustedResult("c2", 2, 80, 200, rangeText('c', 20)+rangeText('d', 100))

	results := mergeGrouped(docChunks(first, second))

	require.Len(t, results, 1)
	assert.Contains(t, results[0].Content, rangeText('b', 20))
	assert.Contains(t, results[0].Content, rangeText('c', 20))
	assert.Contains(t, results[0].Content, rangeText('d', 100))
}

func TestGroupAndMerge_TrustedAdjacentJoinsSeamlessly(t *testing.T) {
	// Adjacent trusted chunks are contiguous in the original document: the
	// merged body must be the exact concatenation, with no separator inserted.
	first := trustedResult("c1", 1, 0, 100, rangeText('a', 100))
	second := trustedResult("c2", 2, 100, 200, rangeText('b', 100))

	results := mergeGrouped(docChunks(first, second))

	require.Len(t, results, 1)
	assert.Equal(t, rangeText('a', 100)+rangeText('b', 100), results[0].Content)
	assert.Equal(t, 200, results[0].EndAt)
}

func TestGroupAndMerge_KeepsAdjacentModelRecordsSeparate(t *testing.T) {
	for _, tt := range []struct {
		name, firstBody, secondBody, firstHeader, secondHeader string
	}{
		{
			name:        "different heading breadcrumbs",
			firstBody:   "M680dn uses cartridge RD-680.\n",
			secondBody:  "M681dh uses cartridge BL-681.\n",
			firstHeader: "# Catalog\n## M680dn", secondHeader: "# Catalog\n## M681dh",
		},
		{
			name:       "legacy chunks with Markdown headings",
			firstBody:  "## M680dn\nM680dn uses cartridge RD-680.\n",
			secondBody: "## M681dh\nM681dh uses cartridge BL-681.\n",
		},
		{
			name:         "identical plain breadcrumbs do not hide a new body heading",
			firstHeader:  "file.pdf > Chapter 2",
			secondHeader: "file.pdf > Chapter 2",
			firstBody:    "M680dn uses cartridge RD-680.\n",
			secondBody:   "\n## M681dh\nM681dh uses cartridge BL-681.\n",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			boundary := runeLen(tt.firstBody)
			first := trustedResult("m680dn", 0, 0, boundary, tt.firstBody)
			first.ContextHeader, first.Score = tt.firstHeader, 0.6
			second := trustedResult("m681dh", 1, boundary, boundary+runeLen(tt.secondBody), tt.secondBody)
			second.ContextHeader, second.Score = tt.secondHeader, 0.99

			results := mergeGrouped(docChunks(first, second))

			require.Len(t, results, 2)
			assert.Equal(t, "m681dh", results[0].ID)
			assert.Equal(t, tt.secondBody, results[0].Content)
			assert.Equal(t, 0.99, results[0].Score)
			assert.Equal(t, "m680dn", results[1].ID)
			assert.Equal(t, tt.firstBody, results[1].Content)
			assert.Equal(t, 0.6, results[1].Score)
		})
	}
}

func TestGroupAndMerge_ModelSubsections(t *testing.T) {
	const firstBody = "## M680dn\n### Specs\nPrint speed 40 ppm.\n"
	const secondBody = "### Cartridge\nCartridge RD-680.\n"
	for _, tt := range []struct {
		name, firstHeader, secondHeader string
		metadata                        types.JSON
		wantGroups                      int
	}{
		{
			name:         "same model with different subsections",
			firstHeader:  "# Catalog\n## M680dn\n### Specs",
			secondHeader: "# Catalog\n## M680dn\n### Cartridge",
			wantGroups:   1,
		},
		{name: "legacy body headings", wantGroups: 1},
		{
			name:         "plain breadcrumbs with a subsection in the body",
			firstHeader:  "file.pdf > M680dn > Specs",
			secondHeader: "file.pdf > M680dn > Cartridge",
			wantGroups:   1,
		},
		{
			name:         "only one Markdown breadcrumb",
			firstHeader:  "# Catalog\n## M680dn",
			secondHeader: "Cartridge",
			wantGroups:   1,
		},
		{
			name:         "plain title inside a breadcrumb",
			firstHeader:  "# Catalog\nSpecs",
			secondHeader: "# Catalog\nCartridge",
			wantGroups:   1,
		},
		{
			name:         "same model in different catalogs",
			firstHeader:  "# Catalog A\n## M680dn\n### Specs",
			secondHeader: "# Catalog B\n## M680dn\n### Cartridge",
			wantGroups:   2,
		},
		{
			name:         "third level records",
			firstHeader:  "# Catalog\n## M680dn\n### Specs",
			secondHeader: "# Catalog\n## M680dn\n### Cartridge",
			metadata:     types.JSON(`{"primary_heading_level":3}`),
			wantGroups:   2,
		},
		{
			name:       "third level records with body headings only",
			metadata:   types.JSON(`{"primary_heading_level":3}`),
			wantGroups: 2,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			boundary := runeLen(firstBody)
			first := trustedResult("specs", 0, 0, boundary, firstBody)
			second := trustedResult("cartridge", 1, boundary, boundary+runeLen(secondBody), secondBody)
			first.ContextHeader, second.ContextHeader = tt.firstHeader, tt.secondHeader
			first.ChunkMetadata, second.ChunkMetadata = tt.metadata, tt.metadata

			results := mergeGrouped(docChunks(first, second))
			require.Len(t, results, tt.wantGroups)
			if tt.wantGroups == 1 {
				assert.Equal(t, firstBody+secondBody, results[0].Content)
				assert.Equal(t, []string{"cartridge"}, results[0].SubChunkID)
			}
		})
	}
}

func TestGroupAndMerge_MixedHeadingLevels(t *testing.T) {
	h2 := types.JSON(`{"primary_heading_level":2}`)
	h3 := types.JSON(`{"primary_heading_level":3}`)
	for _, tt := range []struct {
		name           string
		previous, next types.JSON
		wantGroups     int
	}{
		{"only previous has a level", h3, nil, 2},
		{"only next has a level", nil, h3, 2},
		{"next takes priority", h3, h2, 1},
		{"invalid next uses previous", h3, types.JSON(`{"primary_heading_level":7}`), 2},
		{"both legacy assume H2", nil, nil, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const a, b = "### M680dn\nRD-680\n", "### M681dh\nBL-681"
			first := trustedResult("m680dn", 0, 0, len(a), a)
			second := trustedResult("m681dh", 1, len(a), len(a+b), b)
			first.ChunkMetadata, second.ChunkMetadata = tt.previous, tt.next
			require.Len(t, mergeGrouped(docChunks(first, second)), tt.wantGroups)
		})
	}
}

func TestGroupAndMerge_PreservesMiddleHeadingLevelAcrossPasses(t *testing.T) {
	const a, b, c = "### M680dn\nSpecs\n", "#### Cartridge\nRD-680\n", "### M681dh\nBL-681"
	first := trustedResult("specs", 0, 0, len(a), a)
	middle := trustedResult("cartridge", 1, len(a), len(a+b), b)
	next := trustedResult("m681dh", 2, len(a+b), len(a+b+c), c)
	middle.ChunkMetadata = types.JSON(`{"primary_heading_level":3}`)

	results := docChunks(first, middle, next)
	for range 2 {
		results = mergeGrouped(results)
		require.Len(t, results, 2)
		require.Equal(t, a+b, results[0].Content)
		require.Equal(t, []string{middle.ID}, results[0].SubChunkID)
		require.Equal(t, c, results[1].Content)
	}
}

func TestGroupAndMerge_UsesFacingHeadingsAcrossPasses(t *testing.T) {
	t.Run("a merged tail cannot override the next group's first heading", func(t *testing.T) {
		const a, b, c = "### M680dn\nRD-680\n", "### M681dh\nBL-681\n", "#### Specs\n50 ppm"
		first := trustedResult("m680dn", 0, 0, len(a), a)
		second := trustedResult("m681dh", 1, len(a), len(a+b), b)
		specs := trustedResult("specs", 2, len(a+b), len(a+b+c), c)
		first.ChunkMetadata = types.JSON(`{"primary_heading_level":3}`)
		specs.ChunkMetadata = types.JSON(`{"primary_heading_level":2}`)

		results := mergeGrouped(mergeGrouped(docChunks(first, second, specs)))
		require.Len(t, results, 2)
		require.Equal(t, a, results[0].Content)
		require.Equal(t, b+c, results[1].Content)
	})
	t.Run("a plain first header cannot hide a later Markdown boundary", func(t *testing.T) {
		const a, b, c = "M680dn\n", "RD-680\n", "BL-681"
		first := trustedResult("m680dn", 0, 0, len(a), a)
		part := trustedResult("part", 1, len(a), len(a+b), b)
		next := trustedResult("m681dh", 2, len(a+b), len(a+b+c), c)
		first.ContextHeader = "file.pdf > Chapter 2"
		part.ContextHeader, next.ContextHeader = "## M680dn", "## M681dh"

		results := mergeGrouped(mergeGrouped(docChunks(first, part, next)))
		require.Len(t, results, 2)
		require.Equal(t, a+b, results[0].Content)
		require.Equal(t, c, results[1].Content)
	})
}

func TestMerge_LogsLegacyHeadingFallbackOncePerRun(t *testing.T) {
	var logs bytes.Buffer
	log := logrus.New()
	log.SetLevel(logrus.DebugLevel)
	log.SetOutput(&logs)
	ctx := context.WithValue(t.Context(), types.LoggerContextKey, logrus.NewEntry(log))
	plugin := &PluginMerge{}
	for _, test := range []struct {
		metadata types.JSON
		wantLogs int
	}{
		{nil, 1},
		{types.JSON(`{"primary_heading_level":3}`), 0},
		{nil, 1},
	} {
		logs.Reset()
		manage := &types.ChatManage{}
		for _, doc := range []string{"one", "two"} {
			for i, model := range []string{"M680dn", "M681dh"} {
				manage.RerankResult = append(manage.RerankResult, &types.SearchResult{
					ID: doc + model, KnowledgeID: doc, ChunkIndex: i, ChunkType: "text",
					Content: "## " + model + "\n" + doc, ChunkMetadata: test.metadata,
				})
			}
		}
		require.Nil(t, plugin.OnEvent(ctx, types.CHUNK_MERGE, manage, func() *PluginError { return nil }))
		require.Equal(t, test.wantLogs, strings.Count(logs.String(), "assuming H2 records"))
	}
}

func TestGroupAndMerge_TrustedGapStartsNewGroup(t *testing.T) {
	// A real position gap means content in between is missing: chunks must
	// stay separate instead of being joined with a fabricated separator.
	first := trustedResult("c1", 1, 0, 100, rangeText('a', 100))
	second := trustedResult("c2", 2, 150, 250, rangeText('b', 100))

	results := mergeGrouped(docChunks(first, second))

	require.Len(t, results, 2, "position gap must not merge")
}

func TestGroupAndMerge_RewrittenResultDoesNotTrustCoordinates(t *testing.T) {
	// A result whose content was replaced by the pipeline (parent or neighbor
	// expansion) must never enter the position path, even when the replacement
	// happens to satisfy the length invariant and share boundary text: its
	// stale coordinates must not extend the merged group's range.
	first := trustedResult("c1", 1, 0, 100, rangeText('a', 100))
	rewritten := trustedResult("c2", 2, 80, 200, rangeText('a', 20)+rangeText('b', 100))
	rewritten.ContentRewritten = true

	results := mergeGrouped(docChunks(first, rewritten))

	require.Len(t, results, 1)
	assert.Contains(t, results[0].Content, rangeText('a', 100))
	assert.Contains(t, results[0].Content, rangeText('b', 100))
	assert.Equal(t, 100, results[0].EndAt, "rewritten result must not extend the range via stale coordinates")
}

func TestGroupAndMerge_TrustedContainedSubsumes(t *testing.T) {
	// Range-contained and text-verified: one result whose content is the
	// outer body; the inner chunk is recorded, not duplicated.
	outer := trustedResult("outer", 1, 0, 200, rangeText('a', 200))
	inner := trustedResult("inner", 2, 50, 100, rangeText('a', 50))

	results := mergeGrouped(docChunks(outer, inner))

	require.Len(t, results, 1)
	assert.Equal(t, rangeText('a', 200), results[0].Content)
	assert.ElementsMatch(t, []string{"inner"}, results[0].SubChunkID)
}

func TestGroupAndMerge_TrustedContainedDistinctKeepsBoth(t *testing.T) {
	// Range-contained but textually distinct: both bodies must survive; the
	// inner one must never be dropped on coordinates alone.
	outer := trustedResult("outer", 1, 0, 100, rangeText('a', 100))
	inner := trustedResult("inner", 2, 50, 60, rangeText('b', 10))

	results := mergeGrouped(docChunks(outer, inner))

	require.Len(t, results, 1)
	assert.Contains(t, results[0].Content, rangeText('a', 100))
	assert.Contains(t, results[0].Content, rangeText('b', 10))
	assert.ElementsMatch(t, []string{"inner"}, results[0].SubChunkID)
}

func TestGroupAndMerge_EditedPairKeepsBoth(t *testing.T) {
	first := trustedResult("c1", 1, 0, 100, rangeText('a', 100))
	edited := &types.SearchResult{
		ID: "c2", KnowledgeID: "doc", ChunkType: "text", ChunkIndex: 2, StartAt: 80, EndAt: 200,
		Content: "rewritten body", ContentRevision: 1, Score: 1.0,
	}

	results := mergeGrouped(docChunks(first, edited))

	require.Len(t, results, 1)
	assert.Contains(t, results[0].Content, "rewritten body")
	assert.Contains(t, results[0].Content, rangeText('a', 100))
}

func TestGroupAndMerge_SameLengthRewriteKeepsBoth(t *testing.T) {
	// An edit that happens to keep the splitter length invariant must still
	// never cause the rewritten body to be swallowed on coordinates.
	first := trustedResult("c1", 1, 0, 100, rangeText('a', 100))
	edited := &types.SearchResult{
		ID: "c2", KnowledgeID: "doc", ChunkType: "text", ChunkIndex: 2, StartAt: 80, EndAt: 200,
		Content: rangeText('b', 120), ContentRevision: 1, Score: 1.0,
	}

	results := mergeGrouped(docChunks(first, edited))

	require.Len(t, results, 1)
	assert.Contains(t, results[0].Content, rangeText('a', 100))
	assert.Contains(t, results[0].Content, rangeText('b', 120))
}

func TestGroupAndMerge_InvariantBreakKeepsBoth(t *testing.T) {
	// ContentRevision 0 but length inconsistent with the range (e.g. zero-width
	// table headers, HTML entities): both bodies must survive.
	first := trustedResult("c1", 1, 0, 100, rangeText('a', 100))
	stale := &types.SearchResult{
		ID: "c2", KnowledgeID: "doc", ChunkType: "text", ChunkIndex: 2, StartAt: 80, EndAt: 200,
		Content: "short", Score: 1.0,
	}

	results := mergeGrouped(docChunks(first, stale))

	require.Len(t, results, 1)
	assert.Contains(t, results[0].Content, "short")
	assert.Contains(t, results[0].Content, rangeText('a', 100))
}

func TestGroupAndMerge_StartInversionKeepsBoth(t *testing.T) {
	// A chunk whose StartAt precedes the group's but has a higher ChunkIndex
	// contradicts document order: both bodies must survive.
	first := trustedResult("c1", 1, 100, 200, rangeText('a', 100))
	inverted := trustedResult("c2", 2, 50, 150, rangeText('b', 100))

	results := mergeGrouped(docChunks(first, inverted))

	require.Len(t, results, 1)
	assert.Contains(t, results[0].Content, rangeText('a', 100))
	assert.Contains(t, results[0].Content, rangeText('b', 100))
}

func TestGroupAndMerge_EditedNonSequentialSeparates(t *testing.T) {
	// Edited chunks that are neither text-contained nor index-sequential stay
	// separate results.
	first := &types.SearchResult{
		ID: "c1", KnowledgeID: "doc", ChunkType: "text", ChunkIndex: 1, StartAt: 0, EndAt: 50,
		Content: rangeText('a', 50), ContentRevision: 1, Score: 1.0,
	}
	third := &types.SearchResult{
		ID: "c3", KnowledgeID: "doc", ChunkType: "text", ChunkIndex: 3, StartAt: 200, EndAt: 250,
		Content: rangeText('b', 50), ContentRevision: 1, Score: 1.0,
	}

	results := mergeGrouped(docChunks(first, third))

	require.Len(t, results, 2, "non-sequential edited chunks must not merge")
}

func TestGroupAndMerge_MidGroupDriftKeepsAllBodies(t *testing.T) {
	// When an overlap cannot be trimmed the merged body no longer matches its
	// range; subsequent pairs must still merge safely without losing content.
	c1 := trustedResult("c1", 1, 0, 100, rangeText('a', 100))
	c2 := trustedResult("c2", 2, 90, 200, rangeText('c', 110))
	c3 := trustedResult("c3", 3, 200, 300, rangeText('e', 100))

	results := mergeGrouped(docChunks(c1, c2, c3))

	require.Len(t, results, 1)
	assert.Contains(t, results[0].Content, rangeText('a', 100))
	assert.Contains(t, results[0].Content, rangeText('c', 110))
	assert.Contains(t, results[0].Content, rangeText('e', 100))
	assert.ElementsMatch(t, []string{"c2", "c3"}, results[0].SubChunkID)
}
