package service

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestUpdatedIndexInputKeepsExactBodyAndRawQuestion(t *testing.T) {
	knowledge := &types.Knowledge{Title: "  title  "}
	chunk := &types.Chunk{
		ID: "c", KnowledgeID: "k", KnowledgeBaseID: "kb", IsEnabled: true,
		Content: "  body  ", ContextHeader: "context",
	}
	require.NoError(t, chunk.SetDocumentMetadata(&types.DocumentChunkMetadata{
		GeneratedQuestions: []types.GeneratedQuestion{
			{ID: "q", Question: "  question\n "}, {ID: "blank", Question: "  "},
		},
	}))
	infos, err := buildUpdatedChunkIndexInfos(knowledge, chunk, "document")
	require.NoError(t, err)
	require.Len(t, infos, 2)
	require.Equal(t, "title\ncontext\n\nbody", infos[0].Content)
	require.Equal(t, "title\n  question\n ", infos[1].Content)
	require.Equal(t, types.GeneratedQuestionSourceID("c", "q"), infos[1].SourceID)
	require.Equal(t, "c", infos[1].ChunkID)
	require.Equal(t, "document", infos[1].KnowledgeType)
	require.Equal(t, "  body  ", chunk.Content)
}

func TestFinalIndexRuneBudgetIncludesRawWhitespaceExactlyOnce(t *testing.T) {
	cfg := chunker.SplitterConfig{
		TokenLimit: 32, Languages: []string{"en"}, EmbeddingPrefix: "must-not-be-counted-again",
	}
	budget := chunker.EmbeddingRuneBudget(cfg)
	require.Positive(t, budget)
	boundary := " " + strings.Repeat("界", budget-2) + " "
	require.Equal(t, budget, utf8.RuneCountInString(boundary))
	require.NoError(t, validateFinalIndexInfoBudget([]*types.IndexInfo{{Content: boundary}}, cfg))
	require.ErrorContains(t, validateFinalIndexInfoBudget([]*types.IndexInfo{{Content: boundary + " "}}, cfg),
		"embedding character allowance exceeded")
	require.NoError(t, validateFinalIndexInfoBudget([]*types.IndexInfo{{Content: strings.Repeat("x", budget*2)}},
		chunker.SplitterConfig{}))
}

func TestUpdatedChunkCopyDetachesMetadataAndSourceProof(t *testing.T) {
	original := &types.Chunk{
		Content: "source", ImageInfo: "old", Metadata: types.JSON(`{"parser":"proof"}`),
		RelationChunks: types.JSON(`["a"]`), IndirectRelationChunks: types.JSON(`["b"]`),
		SourceLocators: types.SourceLocators{
			{Type: types.SourceLocatorPDF, Page: 1, BBox: []float64{0, 0, 1, 1}},
		},
	}
	candidate := cloneUpdatedChunkCandidate(original)
	candidate.Content = "replacement"
	candidate.ImageInfo = "new"
	candidate.Metadata[0] = '['
	candidate.RelationChunks[1] = 'x'
	candidate.IndirectRelationChunks[1] = 'y'
	candidate.SourceLocators[0].Page = 2
	candidate.SourceLocators[0].BBox[0] = 0.5
	require.Equal(t, "source", original.Content)
	require.Equal(t, "old", original.ImageInfo)
	require.JSONEq(t, `{"parser":"proof"}`, string(original.Metadata))
	require.Equal(t, types.JSON(`["a"]`), original.RelationChunks)
	require.Equal(t, types.JSON(`["b"]`), original.IndirectRelationChunks)
	require.Equal(t, 1, original.SourceLocators[0].Page)
	require.Zero(t, original.SourceLocators[0].BBox[0])
}

func TestFinalIndexHardCeilingCannotBeDisabledByTokenConfiguration(t *testing.T) {
	for _, limit := range []int{0, 100000} {
		cfg := chunker.SplitterConfig{TokenLimit: limit, Languages: []string{"en"}}
		input := strings.Repeat("x", 20000) + "|0007|12.50%"
		err := validateFinalIndexInfoBudget([]*types.IndexInfo{{Content: input}}, cfg)
		require.ErrorContains(t, err, "character safety ceiling")
		require.ErrorContains(t, err, "source retained")
		boundary := []*types.IndexInfo{{Content: strings.Repeat("x", 20000)}}
		require.NoError(t, validateFinalIndexInfoBudget(boundary, cfg))
	}
}
