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
