package chatpipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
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
// higher-scored copy from another document must not absorb the caption, and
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
			c.KnowledgeID, c.KnowledgeBaseID, c.IsEnabled, c.Flags = doc, "kb", true, 1
		}
	}
	modelInput := func(chat *types.ChatManage) string {
		var b strings.Builder
		for _, r := range chat.MergeResult {
			b.WriteString(getEnrichedPassageForChat(ctx, r))
			b.WriteString("\n")
		}
		return b.String()
	}
	citationDocs := func(chat *types.ChatManage) []string {
		seen := map[string]bool{}
		var docs []string
		for _, s := range expandCitationSources(orderedPipelineReferences(chat)) {
			if !seen[s.KnowledgeID] {
				seen[s.KnowledgeID] = true
				docs = append(docs, s.KnowledgeID)
			}
		}
		return docs
	}
	run := func(
		chunks map[string]*types.Chunk, children map[string][]*types.Chunk, hits []*types.SearchResult,
	) *types.ChatManage {
		chat := &types.ChatManage{}
		chat.Intent = types.IntentKBSearch
		chat.RerankTopK = len(hits)
		chat.SearchResult = hits
		p := &PluginMerge{chunkRepo: &expandChunkRepo{chunks: chunks, children: children}}
		if err := p.OnEvent(ctx, "", chat, next); err != nil {
			t.Fatal(err)
		}
		return chat
	}

	t.Run("inline image with partially overlapping expanded bodies", func(t *testing.T) {
		parent := &types.Chunk{
			ID: "p", ChunkType: types.ChunkTypeParentText,
			Content: shared + image + " Route ends in Orange County.",
		}
		text := &types.Chunk{
			ID: "a", ChunkType: types.ChunkTypeText, ParentChunkID: "p",
			Content: shared, ChunkIndex: 1,
		}
		img := &types.Chunk{
			ID: "b", ChunkType: types.ChunkTypeText, ParentChunkID: "p",
			Content: image, ChunkIndex: 2, ImageInfo: info,
		}
		capChunk := &types.Chunk{
			ID: "c", ChunkType: types.ChunkTypeImageCaption, ParentChunkID: "b",
			Content: caption, ImageInfo: info,
		}
		ocrHit := &types.Chunk{
			ID: "d", ChunkType: types.ChunkTypeImageOCR, ParentChunkID: "b",
			Content: ocr, ImageInfo: info,
		}
		chunks := map[string]*types.Chunk{"p": parent, "a": text, "b": img, "c": capChunk, "d": ocrHit}
		init(chunks, "doc")
		chat := run(chunks, map[string][]*types.Chunk{
			"p": {text, img}, "b": {capChunk, ocrHit},
		}, []*types.SearchResult{hit(text, 0.9), hit(capChunk, 0.8), hit(ocrHit, 0.7)})

		input := modelInput(chat)
		for _, want := range []string{caption, ocr} {
			if !strings.Contains(input, want) {
				t.Errorf("final model input lost %q: %q", want, input)
			}
		}
		docs := citationDocs(chat)
		if len(docs) != 1 || docs[0] != "doc" {
			t.Errorf("citations lost the image children: %v", docs)
		}
	})

	t.Run("shared text across documents keeps the caption's own source", func(t *testing.T) {
		parentA := &types.Chunk{ID: "pa", ChunkType: types.ChunkTypeParentText, Content: shared}
		textA := &types.Chunk{
			ID: "a", ChunkType: types.ChunkTypeText, ParentChunkID: "pa",
			Content: shared, ChunkIndex: 1,
		}
		parentB := &types.Chunk{ID: "pb", ChunkType: types.ChunkTypeParentText, Content: shared + image}
		textB := &types.Chunk{
			ID: "b", ChunkType: types.ChunkTypeText, ParentChunkID: "pb",
			Content: image, ChunkIndex: 2, ImageInfo: info,
		}
		capChunk := &types.Chunk{
			ID: "c", ChunkType: types.ChunkTypeImageCaption, ParentChunkID: "b",
			Content: caption, ImageInfo: info,
		}
		chunks := map[string]*types.Chunk{
			"pa": parentA, "a": textA, "pb": parentB, "b": textB, "c": capChunk,
		}
		for id, c := range chunks {
			doc := "docA"
			if id == "pb" || id == "b" || id == "c" {
				doc = "docB"
			}
			c.KnowledgeID, c.KnowledgeBaseID, c.IsEnabled, c.Flags = doc, "kb", true, 1
		}
		chat := run(chunks, map[string][]*types.Chunk{
			"pa": {textA}, "pb": {textB}, "b": {capChunk},
		}, []*types.SearchResult{hit(textA, 0.9), hit(capChunk, 0.8)})

		input := modelInput(chat)
		if !strings.Contains(input, caption) {
			t.Errorf("final model input lost docB caption: %q", input)
		}
		var docBFound bool
		for _, r := range chat.MergeResult {
			if r.KnowledgeID == "docB" && strings.Contains(getEnrichedPassageForChat(ctx, r), caption) {
				docBFound = true
			}
			if r.KnowledgeID == "docA" && strings.Contains(r.Content, caption) {
				t.Errorf("docA absorbed docB caption: %q", r.Content)
			}
		}
		if !docBFound {
			t.Errorf("docB caption hit lost its own merged result: %+v", chat.MergeResult)
		}
		var both bool
		for _, d := range citationDocs(chat) {
			if d == "docA" {
				both = true
			}
		}
		if !both || !strings.Contains(strings.Join(citationDocs(chat), ","), "docB") {
			t.Errorf("citations lost a document: %v", citationDocs(chat))
		}
	})
}
