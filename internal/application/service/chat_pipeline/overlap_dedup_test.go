package chatpipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// Near-duplicates of similar size collapse to the better-scored one, but a
// short chunk is not dropped just because a much longer text on the same
// topic happens to contain most of its words.
func TestRemovePartialOverlapsSizeGuard(t *testing.T) {
	near := []*types.SearchResult{
		{ID: "a", Content: "alpha beta gamma delta epsilon zeta eta theta", Score: 0.9},
		{ID: "b", Content: "alpha beta gamma delta epsilon zeta eta theta iota", Score: 0.5},
	}
	if got := removePartialOverlaps(context.Background(), near); len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("near-duplicates not collapsed: %+v", got)
	}

	var page strings.Builder
	for i := 0; i < 20; i++ {
		page.WriteString("alpha beta gamma delta epsilon zeta eta theta kappa lambda mu nu xi omicron pi rho ")
		page.WriteString("filler" + string(rune('a'+i)) + " ")
	}
	mixed := []*types.SearchResult{
		{ID: "chunk", Content: "alpha beta gamma delta epsilon zeta eta theta sigma", Score: 0.4},
		{ID: "page", Content: page.String() + " word1 word2 word3 word4 word5 word6 word7 word8 word9 word10" +
			" word11 word12 word13 word14 word15 word16 word17 word18 word19 word20", Score: 0.9},
	}
	if got := removePartialOverlaps(context.Background(), mixed); len(got) != 2 {
		t.Fatalf("short chunk dropped against a much longer text: %+v", got)
	}
}

// A dropped image child's caption or OCR text must survive overlap dedupe even
// when a higher-scored text copy of the same expanded parent wins. Inheriting
// the first caption refreshes the kept body, so a second image child on the
// same parent with its own OCR text is compared against the new body and kept.
func TestCaptionAfterOverlap(t *testing.T) {
	const caption = "Red oval marks the site."
	const ocr = "Grid reference 42 north."
	const info = `[{"url":"map.png","caption":"Red oval marks the site."}]`

	text := strings.Repeat("The transport corridor connects several towns. ", 10)
	image := "![map](map.png)"

	parent := &types.Chunk{
		ID:        "p",
		ChunkType: types.ChunkTypeParentText,
		Content:   text + image,
	}
	a := &types.Chunk{
		ID:            "a",
		ChunkType:     types.ChunkTypeText,
		ParentChunkID: "p",
		Content:       text,
		ChunkIndex:    1,
	}
	b := &types.Chunk{
		ID:            "b",
		ChunkType:     types.ChunkTypeText,
		ParentChunkID: "p",
		Content:       image,
		ChunkIndex:    2,
		ImageInfo:     info,
	}
	c := &types.Chunk{
		ID:            "c",
		ChunkType:     types.ChunkTypeImageCaption,
		ParentChunkID: "b",
		Content:       caption,
		ImageInfo:     info,
	}
	d := &types.Chunk{
		ID:            "d",
		ChunkType:     types.ChunkTypeImageOCR,
		ParentChunkID: "b",
		Content:       ocr,
		ImageInfo:     info,
	}

	repo := &expandChunkRepo{
		chunks: map[string]*types.Chunk{
			"p": parent,
			"a": a,
			"b": b,
			"c": c,
			"d": d,
		},
		children: map[string][]*types.Chunk{
			"p": {a, b},
			"b": {c, d},
		},
	}
	for _, x := range repo.chunks {
		x.KnowledgeID = "doc"
		x.IsEnabled = true
		x.Flags = 1
	}

	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))

	cases := []struct {
		name  string
		hits  []*types.Chunk
		score []float64
		want  []string
	}{
		{"text above caption", []*types.Chunk{a, c}, []float64{0.9, 0.8}, []string{caption}},
		{"caption above text", []*types.Chunk{a, c}, []float64{0.7, 0.8}, []string{caption}},
		{"caption and ocr on one image", []*types.Chunk{a, c, d}, []float64{0.9, 0.8, 0.7}, []string{caption, ocr}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chat := &types.ChatManage{}
			chat.Intent = types.IntentKBSearch
			chat.RerankTopK = len(tc.hits)

			for idx, x := range tc.hits {
				chat.SearchResult = append(chat.SearchResult, &types.SearchResult{
					ID:            x.ID,
					KnowledgeID:   x.KnowledgeID,
					ChunkType:     string(x.ChunkType),
					ChunkIndex:    x.ChunkIndex,
					ParentChunkID: x.ParentChunkID,
					Content:       x.Content,
					ImageInfo:     x.ImageInfo,
					Score:         tc.score[idx],
				})
			}

			p := &PluginMerge{chunkRepo: repo}
			if err := p.OnEvent(ctx, "", chat, func() *PluginError { return nil }); err != nil {
				t.Fatal(err)
			}

			if len(tc.hits) == 2 {
				require.Len(t, chat.MergeResult, 1, "text and caption expanded from one parent should share a slot")
			}
			for _, want := range tc.want {
				found := false
				for _, r := range chat.MergeResult {
					found = found || strings.Contains(r.Content, want) || strings.Contains(r.ImageInfo, want)
				}
				if !found {
					t.Errorf("missing %q in %d merged results", want, len(chat.MergeResult))
				}
			}
		})
	}
}

// Image caption/OCR evidence must stay on the hit that owns its source. A
// higher-scored copy from another parent must not absorb the caption, and
// partially overlapping expanded bodies of one parent must not drop the image
// children either. Check the rendered model input and citations, not just the
// merged result bodies.
func TestOverlapKeepsImageEvidenceOnItsOwnSource(t *testing.T) {
	const caption = "Red oval marks the site."
	const ocr = "Grid reference 42 north."
	const info = `[{"url":"map.png","caption":"Red oval marks the site."}]`
	shared := strings.Repeat("The transport corridor connects several towns. ", 8)
	image := "![map](map.png)"

	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	next := func() *PluginError { return nil }
	hit := func(c *types.Chunk, score float64) *types.SearchResult {
		return &types.SearchResult{
			ID: c.ID, KnowledgeID: c.KnowledgeID, KnowledgeBaseID: c.KnowledgeBaseID,
			ChunkType: string(c.ChunkType), ChunkIndex: c.ChunkIndex,
			ParentChunkID: c.ParentChunkID, Content: c.Content,
			ImageInfo: c.ImageInfo, Score: score,
		}
	}
	init := func(chunks map[string]*types.Chunk, doc string) {
		for _, c := range chunks {
			c.KnowledgeID, c.KnowledgeBaseID, c.IsEnabled, c.Flags = doc, "kb-1", true, 1
		}
	}
	checkSources := func(t *testing.T, chat *types.ChatManage, want ...*types.Chunk) {
		t.Helper()
		chat.Query = "Where is the site?"
		chat.SummaryConfig = types.SummaryConfig{Prompt: "system", ContextTemplate: "{{query}}\n{{contexts}}"}
		require.Nil(t, (&PluginIntoChatMessage{}).OnEvent(ctx, types.INTO_CHAT_MESSAGE, chat, next))
		messages, _ := prepareMessagesWithModelContext(ctx, chat)
		require.NotEmpty(t, messages)
		input := messages[len(messages)-1].Content
		sources := make(map[string]string)
		for _, source := range expandCitationSources(orderedPipelineReferences(chat)) {
			sources[source.ID] = source.KnowledgeID
		}
		for _, c := range want {
			require.Contains(t, input, strings.TrimSpace(c.Content), "missing model context for %s", c.ID)
			require.Equal(t, c.KnowledgeID, sources[c.ID], "missing or incorrect citation for %s", c.ID)
		}
	}
	run := func(
		t *testing.T,
		chunks map[string]*types.Chunk, children map[string][]*types.Chunk, hits []*types.SearchResult,
	) *types.ChatManage {
		t.Helper()
		chat := &types.ChatManage{}
		chat.Intent = types.IntentKBSearch
		chat.RerankTopK = len(hits)
		chat.SearchResult = hits
		p := &PluginMerge{chunkRepo: &expandChunkRepo{chunks: chunks, children: children}}
		require.Nil(t, p.OnEvent(ctx, "", chat, next))
		return chat
	}

	t.Run("inline image with partially overlapping expanded bodies", func(t *testing.T) {
		parent := &types.Chunk{
			ID: "parent", ChunkType: types.ChunkTypeParentText,
			Content: shared + image + " Route ends in Orange County.",
		}
		text := &types.Chunk{
			ID: "text-hit", ChunkType: types.ChunkTypeText, ParentChunkID: "parent",
			Content: shared, ChunkIndex: 1,
		}
		img := &types.Chunk{
			ID: "image-text", ChunkType: types.ChunkTypeText, ParentChunkID: "parent",
			Content: image, ChunkIndex: 2, ImageInfo: info,
		}
		capChunk := &types.Chunk{
			ID: "caption-hit", ChunkType: types.ChunkTypeImageCaption, ParentChunkID: "image-text",
			Content: caption, ImageInfo: info,
		}
		ocrHit := &types.Chunk{
			ID: "ocr-hit", ChunkType: types.ChunkTypeImageOCR, ParentChunkID: "image-text",
			Content: ocr, ImageInfo: info,
		}
		chunks := map[string]*types.Chunk{
			parent.ID: parent, text.ID: text, img.ID: img, capChunk.ID: capChunk, ocrHit.ID: ocrHit,
		}
		init(chunks, "doc-1")
		chat := run(t, chunks, map[string][]*types.Chunk{
			parent.ID: {text, img}, img.ID: {capChunk, ocrHit},
		}, []*types.SearchResult{hit(text, 0.9), hit(capChunk, 0.8), hit(ocrHit, 0.7)})

		checkSources(t, chat, capChunk, ocrHit)
	})

	checkSeparateParents := func(t *testing.T, imageDoc string) {
		t.Helper()
		parentA := &types.Chunk{ID: "parent-a", ChunkType: types.ChunkTypeParentText, Content: shared}
		textA := &types.Chunk{
			ID: "text-hit", ChunkType: types.ChunkTypeText, ParentChunkID: "parent-a",
			Content: shared, ChunkIndex: 1,
		}
		parentB := &types.Chunk{ID: "parent-b", ChunkType: types.ChunkTypeParentText, Content: shared + image}
		textB := &types.Chunk{
			ID: "image-text", ChunkType: types.ChunkTypeText, ParentChunkID: "parent-b",
			Content: image, ChunkIndex: 2, ImageInfo: info,
		}
		capChunk := &types.Chunk{
			ID: "caption-hit", ChunkType: types.ChunkTypeImageCaption, ParentChunkID: "image-text",
			Content: caption, ImageInfo: info,
		}
		chunks := map[string]*types.Chunk{
			parentA.ID: parentA, textA.ID: textA, parentB.ID: parentB, textB.ID: textB, capChunk.ID: capChunk,
		}
		init(chunks, "doc-a")
		parentB.KnowledgeID, textB.KnowledgeID, capChunk.KnowledgeID = imageDoc, imageDoc, imageDoc
		chat := run(t, chunks, map[string][]*types.Chunk{
			parentA.ID: {textA}, parentB.ID: {textB}, textB.ID: {capChunk},
		}, []*types.SearchResult{hit(textA, 0.9), hit(capChunk, 0.8)})

		checkSources(t, chat, textA, capChunk)
		require.ElementsMatch(t, []string{textA.ID, capChunk.ID}, searchResultIDs(chat.MergeResult))
		for _, r := range chat.MergeResult {
			if r.ID == textA.ID {
				require.NotContains(t, r.Content, caption, "caption attached to the wrong parent")
			}
		}
	}
	t.Run("shared text across documents", func(t *testing.T) {
		checkSeparateParents(t, "doc-b")
	})
	t.Run("shared text across parents of one document", func(t *testing.T) {
		checkSeparateParents(t, "doc-a")
	})
}
