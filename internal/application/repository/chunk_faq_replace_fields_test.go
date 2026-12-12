package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestListAllFAQChunksByKnowledgeID_LoadsReplacePlannerFields asserts that the
// FAQ chunk listing loads every field the FAQ replace planner compares
// (ContentHash, TagID, IsEnabled, Flags and Metadata). Selecting only
// id and content_hash left those fields zero, so a repeated identical
// replace import misjudged every stored entry as changed and deleted and
// reindexed it.
func TestListAllFAQChunksByKnowledgeID_LoadsReplacePlannerFields(t *testing.T) {
	db := setupChunkTestDB(t)
	repo := NewChunkRepository(db)
	ctx := context.Background()

	kbID := uuid.New().String()
	knowledgeID := uuid.New().String()
	otherKnowledgeID := uuid.New().String()

	tagID := uuid.New().String()
	chunk := &types.Chunk{
		ID:              uuid.New().String(),
		TenantID:        1,
		KnowledgeBaseID: kbID,
		KnowledgeID:     knowledgeID,
		ChunkType:       types.ChunkTypeFAQ,
		TagID:           tagID,
		IsEnabled:       true,
		Flags:           types.ChunkFlagRecommended,
		Status:          int(types.ChunkStatusIndexed),
	}
	require.NoError(t, chunk.SetFAQMetadata(&types.FAQChunkMetadata{
		StandardQuestion: "标准问",
		Answers:          []string{"答案"},
		AnswerStrategy:   types.AnswerStrategyRandom,
	}))
	require.NotEmpty(t, chunk.ContentHash)
	require.NoError(t, db.Create(chunk).Error)

	// A FAQ chunk under another knowledge must not leak into the result.
	other := &types.Chunk{
		ID:              uuid.New().String(),
		TenantID:        1,
		KnowledgeBaseID: kbID,
		KnowledgeID:     otherKnowledgeID,
		ChunkType:       types.ChunkTypeFAQ,
		Status:          int(types.ChunkStatusIndexed),
	}
	require.NoError(t, db.Create(other).Error)

	chunks, err := repo.ListAllFAQChunksByKnowledgeID(ctx, 1, knowledgeID)
	require.NoError(t, err)
	require.Len(t, chunks, 1)

	got := chunks[0]
	assert.Equal(t, chunk.ID, got.ID)
	assert.Equal(t, chunk.ContentHash, got.ContentHash)
	assert.Equal(t, tagID, got.TagID)
	assert.True(t, got.IsEnabled)
	assert.True(t, got.Flags.HasFlag(types.ChunkFlagRecommended))

	meta, err := got.FAQMetadata()
	require.NoError(t, err)
	require.NotNil(t, meta)
	assert.Equal(t, "标准问", meta.StandardQuestion)
	assert.Equal(t, types.AnswerStrategyRandom, meta.AnswerStrategy)
}
