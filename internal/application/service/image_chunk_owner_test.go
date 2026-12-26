package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

func TestImageChunkOwnerUsesExactTargets(t *testing.T) {
	chunks := []types.ParsedChunk{
		{
			ChunkID: "first",
			Content: "unrelated",
		},
		{
			ChunkID: "prefix",
			Content: "![image](resource://abc-more)",
		},
		{
			ChunkID: "actual",
			Content: "![image](resource://abc)",
		},
	}
	require.Equal(t, "actual", imageChunkOwner("resource://abc", chunks))
	require.Empty(t, imageChunkOwner("resource://missing", chunks))
	require.Empty(t, imageChunkOwner("", chunks))
	require.Empty(t,
		imageChunkOwner("resource://abc",
			append(chunks,
				types.ParsedChunk{
					ChunkID: "duplicate",
					Content: "![same](resource://abc)",
				})))
	require.Empty(t,
		imageChunkOwner("resource://abc",
			[]types.ParsedChunk{{
				ChunkID: "prose",
				Content: "resource://abc",
			}}))
}

func TestImageChunkOwnerResolvesChunkOverlap(t *testing.T) {
	const imgURL = "local://images/overlap-fig.png"
	// Build a Chinese document so multi-byte UTF-8 rune offsets are exercised.
	prefix := strings.Repeat("甲", 180)
	imgTag := fmt.Sprintf("![架构图](%s)", imgURL)
	suffix := strings.Repeat("乙", 220)
	doc := prefix + "\n\n" + imgTag + "\n\n" + suffix

	split := chunker.SplitText(doc, chunker.SplitterConfig{
		ChunkSize:    260,
		ChunkOverlap: 100,
		Separators:   []string{"\n\n", "\n", "。"},
	})
	require.GreaterOrEqual(t, len(split), 2, "test document must split into overlapping chunks")

	parsed := make([]types.ParsedChunk, len(split))
	matchedCount := 0
	firstMatchID := ""
	for i, c := range split {
		id := fmt.Sprintf("chunk-%d", i)
		parsed[i] = types.ParsedChunk{
			ChunkID: id,
			Content: c.Content,
			Seq:     c.Seq,
			Start:   c.Start,
			End:     c.End,
		}
		if strings.Contains(c.Content, imgURL) {
			matchedCount++
			if firstMatchID == "" {
				firstMatchID = id
			}
		}
	}
	require.GreaterOrEqual(t, matchedCount, 2, "image must fall inside chunk_overlap to reproduce the bug")
	require.Equal(t, firstMatchID, imageChunkOwner(imgURL, parsed))

	// Order of the chunks slice must not affect ownership: earliest Start wins.
	reversed := make([]types.ParsedChunk, len(parsed))
	for i := range parsed {
		reversed[i] = parsed[len(parsed)-1-i]
	}
	require.Equal(t, firstMatchID, imageChunkOwner(imgURL, reversed))
}

func TestImageChunkOwnerResolvesHTMLImageOverlapAndSyntheticHeader(t *testing.T) {
	const imgURL = "local://images/html-fig.png"
	doc := strings.Repeat("前", 40) + `<img alt="图" src=" ` + imgURL + ` ">` + strings.Repeat("后", 40)
	runes := []rune(doc)
	c0Content := string(runes[:100])
	c1Raw := string(runes[30:])
	// Simulate a synthetic table header prepended to c1 whose rune count exceeds End-Start.
	syntheticHeader := "| ColA | ColB |\n| --- | --- |\n"
	c1Content := syntheticHeader + c1Raw

	chunks := []types.ParsedChunk{
		{
			ChunkID: "chunk-0",
			Content: c0Content,
			Seq:     0,
			Start:   0,
			End:     utf8.RuneCountInString(c0Content),
		},
		{
			ChunkID: "chunk-1",
			Content: c1Content,
			Seq:     1,
			Start:   30,
			End:     len(runes),
		},
	}

	require.Contains(t, c0Content, imgURL)
	require.Contains(t, c1Raw, imgURL)
	require.Equal(t, "chunk-0", imageChunkOwner(imgURL, chunks))
}

func TestImageChunkOwnerKeepsGenuineDuplicatesUnowned(t *testing.T) {
	const logoURL = "local://images/logo.png"
	// Same URL appears twice in distinct positions of the document, even though
	// chunk-0 and chunk-1 overlap in the middle.
	img := fmt.Sprintf("![logo](%s)", logoURL)
	doc := "开篇 " + img + " " + strings.Repeat("中", 120) + " 结尾 " + img
	runes := []rune(doc)
	mid := len(runes) / 2
	c0Content := string(runes[:mid+20])
	c1Content := string(runes[mid-20:])

	chunks := []types.ParsedChunk{
		{
			ChunkID: "chunk-0",
			Content: c0Content,
			Seq:     0,
			Start:   0,
			End:     utf8.RuneCountInString(c0Content),
		},
		{
			ChunkID: "chunk-1",
			Content: c1Content,
			Seq:     1,
			Start:   mid - 20,
			End:     len(runes),
		},
	}

	require.Empty(t, imageChunkOwner(logoURL, chunks))
}

func TestImageChunkOwnerResolvesParentChildOverlap(t *testing.T) {
	const imgURL = "local://images/pc-fig.png"
	img := fmt.Sprintf("![流程图](%s)", imgURL)
	// Use multi-paragraph text so the child splitter naturally places img inside
	// the overlap window shared by adjacent child chunks under the same parent.
	before := strings.Repeat(strings.Repeat("甲", 45)+"\n\n", 3)
	after := strings.Repeat("\n\n"+strings.Repeat("乙", 45), 6)
	doc := before + img + after

	parentCfg := chunker.SplitterConfig{
		ChunkSize:    600,
		ChunkOverlap: 100,
		Separators:   []string{"\n\n", "\n", "。"},
	}
	childCfg := chunker.SplitterConfig{
		ChunkSize:    200,
		ChunkOverlap: 100,
		Separators:   []string{"\n\n", "\n", "。"},
	}

	pc := chunker.SplitTextParentChild(doc, parentCfg, childCfg)
	require.NotEmpty(t, pc.Children)

	parsed := make([]types.ParsedChunk, len(pc.Children))
	matched := 0
	earliestID := ""
	earliestStart := 1 << 30
	for i, c := range pc.Children {
		id := fmt.Sprintf("child-%d", i)
		parsed[i] = types.ParsedChunk{
			ChunkID:     id,
			Content:     c.Content,
			Seq:         c.Seq,
			Start:       c.Start,
			End:         c.End,
			ParentIndex: c.ParentIndex,
		}
		if strings.Contains(c.Content, imgURL) {
			matched++
			if c.Start < earliestStart {
				earliestStart = c.Start
				earliestID = id
			}
		}
	}
	require.GreaterOrEqual(t, matched, 2, "image should appear in multiple overlapping child chunks")
	ownerID := imageChunkOwner(imgURL, parsed)
	require.Equal(t, earliestID, ownerID)

	// Verify retrieval enrichment recovers image_info through the resolved ParentChunkID.
	infoJSON, err := json.Marshal([]types.ImageInfo{{
		URL:     imgURL,
		Caption: "系统架构流程图",
		OCRText: "检索管线",
	}})
	require.NoError(t, err)

	imgChild := &types.Chunk{
		ID:            "img-caption-1",
		ChunkType:     types.ChunkTypeImageCaption,
		ParentChunkID: ownerID,
		ImageInfo:     string(infoJSON),
		IsEnabled:     true,
	}
	repo := &overlapImageEnrichRepo{children: []*types.Chunk{imgChild}}
	results := []*types.SearchResult{{
		ID:      ownerID,
		Content: parsed[0].Content,
	}}
	searchutil.EnrichSearchResultsImageInfo(context.Background(), repo, 1, results)
	require.NotEmpty(t, results[0].ImageInfo, "retrieval result must receive image_info via ParentChunkID")
	require.Contains(t, results[0].ImageInfo, imgURL)
	require.Contains(t, results[0].ImageInfo, "系统架构流程图")
}

type overlapImageEnrichRepo struct {
	interfaces.ChunkRepository
	children []*types.Chunk
}

func (r *overlapImageEnrichRepo) ListChunksByParentIDs(
	_ context.Context,
	_ uint64,
	parentIDs []string,
) ([]*types.Chunk, error) {
	want := make(map[string]bool, len(parentIDs))
	for _, id := range parentIDs {
		want[id] = true
	}
	var out []*types.Chunk
	for _, c := range r.children {
		if want[c.ParentChunkID] {
			out = append(out, c)
		}
	}
	return out, nil
}
