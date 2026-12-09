package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type recommendationSearchKB struct {
	interfaces.KnowledgeBaseService
}

func (*recommendationSearchKB) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return &types.KnowledgeBase{ID: "faq", Type: types.KnowledgeBaseTypeFAQ}, nil
}

func (*recommendationSearchKB) HybridSearch(
	_ context.Context, _ string, p types.SearchParams,
) ([]*types.SearchResult, error) {
	results := []*types.SearchResult{{ID: "hidden", Score: 0.9}, {ID: "recommended", Score: 0.8}}
	if len(p.TagIDs) > 0 && p.TagIDs[0] == "second-tag" {
		results = []*types.SearchResult{{ID: "second", Score: 0.95}}
	}
	if p.MatchCount < len(results) {
		results = results[:p.MatchCount]
	}
	return results, nil
}

type recommendationTags struct {
	interfaces.KnowledgeTagRepository
}

func (*recommendationTags) GetBySeqIDs(_ context.Context, _ uint64, ids []int64) ([]*types.KnowledgeTag, error) {
	if len(ids) > 0 && ids[0] == 2 {
		return []*types.KnowledgeTag{{ID: "second-tag", SeqID: 2, Name: "Second"}}, nil
	}
	return []*types.KnowledgeTag{{ID: "tag", SeqID: 1, Name: "Tag"}}, nil
}

func (*recommendationTags) GetByIDs(_ context.Context, _ uint64, ids []string) ([]*types.KnowledgeTag, error) {
	return []*types.KnowledgeTag{{ID: "tag", SeqID: 1, Name: "Tag"}, {ID: "second-tag", SeqID: 2, Name: "Second"}}, nil
}

func TestSearchFAQEntriesOnlyRecommended(t *testing.T) {
	makeChunk := func(id string, seq int64, flags types.ChunkFlags) *types.Chunk {
		c := &types.Chunk{
			ID: id, SeqID: seq, TenantID: 1, KnowledgeBaseID: "faq", ChunkType: types.ChunkTypeFAQ,
			IsEnabled: true, Flags: flags, TagID: "tag",
		}
		require.NoError(t, c.SetFAQMetadata(&types.FAQChunkMetadata{StandardQuestion: id, Answers: []string{"answer"}}))
		return c
	}
	chunks := &tenantScopedFAQChunkRepo{chunks: map[string]*types.Chunk{
		"hidden": makeChunk("hidden", 1, 0), "recommended": makeChunk("recommended", 2, types.ChunkFlagRecommended),
		"second": makeChunk("second", 3, types.ChunkFlagRecommended),
	}}
	chunks.chunks["second"].TagID = "second-tag"
	s := &knowledgeService{kbService: &recommendationSearchKB{}, chunkRepo: chunks, tagRepo: &recommendationTags{}}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	for _, tags := range [][]int64{nil, {1}} {
		req := &types.FAQSearchRequest{
			QueryText: "question", MatchCount: 1, OnlyRecommended: true, FirstPriorityTagIDs: tags,
		}
		entries, err := s.SearchFAQEntries(ctx, "faq", req)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		require.Equal(t, "recommended", entries[0].ChunkID)
		require.True(t, entries[0].IsRecommended)
	}
	entries, err := s.SearchFAQEntries(ctx, "faq", &types.FAQSearchRequest{
		QueryText: "question", MatchCount: 1, OnlyRecommended: true,
		FirstPriorityTagIDs: []int64{1}, SecondPriorityTagIDs: []int64{2},
	})
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "recommended", entries[0].ChunkID)
	chunks.chunks["recommended"].Flags = 0
	entries, err = s.SearchFAQEntries(ctx, "faq", &types.FAQSearchRequest{
		QueryText: "question", MatchCount: 1, OnlyRecommended: true,
	})
	require.NoError(t, err)
	require.Empty(t, entries)
	entries, err = s.SearchFAQEntries(ctx, "faq", &types.FAQSearchRequest{QueryText: "question", MatchCount: 1})
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "hidden", entries[0].ChunkID)
}
