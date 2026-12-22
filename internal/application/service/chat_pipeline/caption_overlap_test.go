package chatpipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestCaptionAfterOverlap(t *testing.T) {
	const caption = "Red oval marks the site."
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

	repo := &expandChunkRepo{
		chunks: map[string]*types.Chunk{
			"p": parent,
			"a": a,
			"b": b,
			"c": c,
		},
		children: map[string][]*types.Chunk{
			"p": {a, b},
			"b": {c},
		},
	}
	for _, x := range repo.chunks {
		x.KnowledgeID = "doc"
		x.IsEnabled = true
		x.Flags = 1
	}

	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))

	for _, score := range []float64{0.9, 0.7} {
		chat := &types.ChatManage{}
		chat.Intent = types.IntentKBSearch
		chat.RerankTopK = 2

		for _, x := range []*types.Chunk{a, c} {
			s := 0.8
			if x == a {
				s = score
			}
			chat.SearchResult = append(chat.SearchResult, &types.SearchResult{
				ID:            x.ID,
				KnowledgeID:   x.KnowledgeID,
				ChunkType:     string(x.ChunkType),
				ChunkIndex:    x.ChunkIndex,
				ParentChunkID: x.ParentChunkID,
				Content:       x.Content,
				ImageInfo:     x.ImageInfo,
				Score:         s,
			})
		}

		p := &PluginMerge{chunkRepo: repo}
		if err := p.OnEvent(ctx, "", chat, func() *PluginError { return nil }); err != nil {
			t.Fatal(err)
		}

		found := false
		for _, r := range chat.MergeResult {
			found = found || strings.Contains(r.Content, caption) || strings.Contains(r.ImageInfo, caption)
			for _, s := range r.CitationSources {
				found = found || strings.Contains(s.Content, caption)
			}
		}
		t.Logf("text=%.1f caption=0.8 results=%d found=%t", score, len(chat.MergeResult), found)
		if !found {
			t.Error("missing caption")
		}
	}
}
