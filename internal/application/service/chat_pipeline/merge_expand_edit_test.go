package chatpipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type expandChunkRepo struct {
	interfaces.ChunkRepository
	chunks   map[string]*types.Chunk
	children map[string][]*types.Chunk
}

func (r *expandChunkRepo) ListChunksByParentIDs(
	_ context.Context, _ uint64, parentIDs []string,
) ([]*types.Chunk, error) {
	var chunks []*types.Chunk
	for _, parentID := range parentIDs {
		chunks = append(chunks, r.children[parentID]...)
	}
	return chunks, nil
}

func (r *expandChunkRepo) ListChunksByID(
	_ context.Context, _ uint64, ids []string,
) ([]*types.Chunk, error) {
	chunks := make([]*types.Chunk, 0, len(ids))
	for _, id := range ids {
		if chunk := r.chunks[id]; chunk != nil {
			chunks = append(chunks, chunk)
		}
	}
	return chunks, nil
}

func (r *expandChunkRepo) ListChunksByIDOnly(
	_ context.Context, ids []string,
) ([]*types.Chunk, error) {
	chunks := make([]*types.Chunk, 0, len(ids))
	for _, id := range ids {
		if chunk := r.chunks[id]; chunk != nil {
			chunks = append(chunks, chunk)
		}
	}
	return chunks, nil
}

func (r *expandChunkRepo) ListChunksByParentIDsOnly(
	_ context.Context, parentIDs []string,
) ([]*types.Chunk, error) {
	var chunks []*types.Chunk
	for _, parentID := range parentIDs {
		chunks = append(chunks, r.children[parentID]...)
	}
	return chunks, nil
}

func TestExpandShortContextKeepsSourceCoordinates(t *testing.T) {
	repo := &expandChunkRepo{chunks: map[string]*types.Chunk{
		"prev": {ID: "prev", KnowledgeID: "doc", ChunkType: types.ChunkTypeText, Content: "edited previous body", NextChunkID: "base"},
		"base": {ID: "base", KnowledgeID: "doc", ChunkType: types.ChunkTypeText, Content: "edited base body", PreChunkID: "prev", NextChunkID: "next", StartAt: 100, EndAt: 120},
		"next": {ID: "next", KnowledgeID: "doc", ChunkType: types.ChunkTypeText, Content: "edited next body", PreChunkID: "base"},
	}}
	plugin := &PluginMerge{chunkRepo: repo}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	result := &types.SearchResult{
		ID: "base", KnowledgeID: "doc", ChunkType: string(types.ChunkTypeText),
		Content: "edited base body", StartAt: 100, EndAt: 120,
	}

	got := plugin.expandShortContextWithNeighbors(ctx, []*types.SearchResult{result})
	if len(got) != 1 {
		t.Fatalf("result count = %d, want 1", len(got))
	}
	if got[0].StartAt != 100 || got[0].EndAt != 120 {
		t.Fatalf("source coordinates changed to [%d,%d)", got[0].StartAt, got[0].EndAt)
	}
	for _, want := range []string{"edited previous body", "edited base body", "edited next body"} {
		if !strings.Contains(got[0].Content, want) {
			t.Fatalf("expanded content missing %q: %q", want, got[0].Content)
		}
	}
}

func TestExpandShortContextStopsAtModelRecordBoundary(t *testing.T) {
	first := &types.Chunk{
		ID: "m680dn", KnowledgeID: "doc", ChunkType: types.ChunkTypeText,
		Content:     "## M680dn\nM680dn uses cartridge RD-680.",
		NextChunkID: "m681dh",
	}
	second := &types.Chunk{
		ID: "m681dh", KnowledgeID: "doc", ChunkType: types.ChunkTypeText,
		Content:    "## M681dh\nM681dh uses cartridge BL-681.",
		PreChunkID: "m680dn", NextChunkID: "m681dh-continuation",
	}
	continuation := &types.Chunk{
		ID: "m681dh-continuation", KnowledgeID: "doc", ChunkType: types.ChunkTypeText,
		Content: "The BL-681 cartridge fits in tray two.", PreChunkID: "m681dh",
	}
	plugin := &PluginMerge{chunkRepo: &expandChunkRepo{chunks: map[string]*types.Chunk{
		first.ID: first, second.ID: second, continuation.ID: continuation,
	}}}

	for _, matched := range []*types.Chunk{first, second, continuation} {
		t.Run(matched.ID, func(t *testing.T) {
			result := &types.SearchResult{
				ID: matched.ID, KnowledgeID: matched.KnowledgeID, ChunkType: string(matched.ChunkType),
				Content: matched.Content,
			}
			got := plugin.expandShortContextWithNeighbors(t.Context(), []*types.SearchResult{result})
			require.Len(t, got, 1)
			if matched == first {
				require.Equal(t, first.Content, got[0].Content)
				return
			}
			require.Contains(t, got[0].Content, second.Content)
			require.Contains(t, got[0].Content, continuation.Content)
			require.NotContains(t, got[0].Content, "RD-680")
			require.NotContains(t, got[0].SubChunkID, first.ID)
		})
	}
}

func TestExpandShortContextIncludesModelSubsections(t *testing.T) {
	for _, tt := range []struct {
		name, specsHeader, cartridgeHeader, otherHeader string
		metadata                                        types.JSON
	}{
		{
			name:            "heading paths",
			specsHeader:     "# Catalog\n## M680dn\n### Specs",
			cartridgeHeader: "# Catalog\n## M680dn\n### Cartridge",
			otherHeader:     "# Catalog\n## M681dh\n### Specs",
		},
		{name: "legacy body headings"},
		{
			name:            "plain breadcrumbs use body headings on both hops",
			specsHeader:     "file.pdf > Chapter 2 > Specs",
			cartridgeHeader: "file.pdf > Chapter 2 > Cartridge",
			otherHeader:     "file.pdf > Chapter 2 > Cartridge",
		},
		{
			name:            "third level records",
			specsHeader:     "# Catalog\n## Printers\n### M680dn\n#### Specs",
			cartridgeHeader: "# Catalog\n## Printers\n### M680dn\n#### Cartridge",
			otherHeader:     "# Catalog\n## Printers\n### M681dh\n#### Specs",
			metadata:        types.JSON(`{"primary_heading_level":3}`),
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			specs := &types.Chunk{
				ID: "specs", KnowledgeID: "doc", ChunkType: types.ChunkTypeText,
				ContextHeader: tt.specsHeader, Content: "Print speed 40 ppm.",
				NextChunkID: "cartridge", Metadata: tt.metadata,
			}
			cartridge := &types.Chunk{
				ID: "cartridge", KnowledgeID: "doc", ChunkType: types.ChunkTypeText,
				ContextHeader: tt.cartridgeHeader, Content: "Cartridge RD-680.",
				PreChunkID: "specs", NextChunkID: "other", Metadata: tt.metadata,
			}
			other := &types.Chunk{
				ID: "other", KnowledgeID: "doc", ChunkType: types.ChunkTypeText,
				ContextHeader: tt.otherHeader, Content: "M681dh prints 50 ppm.",
				PreChunkID: "cartridge", Metadata: tt.metadata,
			}
			if !strings.HasPrefix(tt.specsHeader, "#") {
				specs.Content = "## M680dn\n### Specs\n" + specs.Content
				cartridge.Content = "### Cartridge\n" + cartridge.Content
				other.Content = "## M681dh\n### Specs\n" + other.Content
			}
			plugin := &PluginMerge{chunkRepo: &expandChunkRepo{chunks: map[string]*types.Chunk{
				specs.ID: specs, cartridge.ID: cartridge, other.ID: other,
			}}}
			for _, hit := range []*types.Chunk{specs, cartridge} {
				result := &types.SearchResult{
					ID: hit.ID, KnowledgeID: hit.KnowledgeID, ChunkType: hit.ChunkType, Content: hit.Content,
				}
				got := plugin.expandShortContextWithNeighbors(t.Context(), []*types.SearchResult{result})
				require.Len(t, got, 1)
				require.Contains(t, got[0].Content, specs.Content)
				require.Contains(t, got[0].Content, cartridge.Content)
				require.NotContains(t, got[0].Content, "M681dh")
				require.NotContains(t, got[0].SubChunkID, other.ID)
			}
		})
	}
}

func TestExpandShortContextMixedHeadingLevels(t *testing.T) {
	first := &types.Chunk{
		ID: "a", KnowledgeID: "doc", ChunkType: types.ChunkTypeText,
		Content: "### M680dn\nRD-680", NextChunkID: "b",
	}
	second := &types.Chunk{
		ID: "b", KnowledgeID: "doc", ChunkType: types.ChunkTypeText,
		Content: "### M681dh\nBL-681", PreChunkID: "a",
	}
	plugin := &PluginMerge{chunkRepo: &expandChunkRepo{chunks: map[string]*types.Chunk{
		first.ID: first, second.ID: second,
	}}}
	for _, parsed := range []*types.Chunk{first, second} {
		parsed.Metadata = types.JSON(`{"primary_heading_level":3}`)
		for _, hit := range []*types.Chunk{first, second} {
			result := &types.SearchResult{
				ID: hit.ID, KnowledgeID: hit.KnowledgeID, ChunkType: string(hit.ChunkType), Content: hit.Content,
			}
			got := plugin.expandShortContextWithNeighbors(t.Context(), []*types.SearchResult{result})
			require.Equal(t, hit.Content, got[0].Content, "parsed=%s hit=%s", parsed.ID, hit.ID)
			require.Empty(t, got[0].SubChunkID)
		}
		parsed.Metadata = nil
	}
}

func TestExpandShortContextKeepsParentExpandedContent(t *testing.T) {
	parent := &types.Chunk{
		ID: "parent", KnowledgeID: "doc", ChunkType: types.ChunkTypeParentText,
		Content: "Parent context paragraph.\n\n## 截图\n\n![shot](u1)",
	}
	child := &types.Chunk{
		ID: "child-a", KnowledgeID: "doc", ChunkType: types.ChunkTypeText,
		ParentChunkID: "parent", Content: strings.Repeat("文", 200),
	}
	repo := &expandChunkRepo{chunks: map[string]*types.Chunk{"parent": parent, "child-a": child}}
	plugin := &PluginMerge{chunkRepo: repo}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	result := &types.SearchResult{
		ID: "child-a", KnowledgeID: "doc", ChunkType: string(types.ChunkTypeText),
		ParentChunkID: "parent", Content: child.Content,
	}

	resolved := plugin.resolveParentChunks(ctx, &types.ChatManage{}, []*types.SearchResult{result})
	before := resolved[0].Content
	if !strings.Contains(before, "Parent context paragraph.") {
		t.Fatalf("parent context was not resolved: %q", before)
	}
	expanded := plugin.expandShortContextWithNeighbors(ctx, resolved)
	if expanded[0].Content != before {
		t.Fatalf("expandShortContextWithNeighbors overwrote parent-expanded content: got %q, want %q",
			expanded[0].Content, before)
	}
}
