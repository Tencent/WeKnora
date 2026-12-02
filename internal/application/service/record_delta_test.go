package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func recordChunk(sheet, key, content string) types.ParsedChunk {
	return types.ParsedChunk{
		Content: content,
		SourceLocators: types.SourceLocators{{
			Type: "sheet", Sheet: sheet, SourceID: key, RowStart: 2, RowEnd: 2,
		}},
	}
}

func TestStableRecordPlanReusesUnchangedAndIsolatesChanges(t *testing.T) {
	oldA := recordChunk("背包", "上限", "背包不设上限制")
	oldB := recordChunk("背包", "名称", "道具名称")
	metadataA, ok := recordMetadata(oldA.SourceLocators, oldA.Content, "")
	require.True(t, ok)
	metadataB, ok := recordMetadata(oldB.SourceLocators, oldB.Content, "")
	require.True(t, ok)
	existing := []*types.Chunk{
		{ID: "a", ChunkType: types.ChunkTypeText, Content: oldA.Content, Metadata: metadataA},
		{ID: "b", ChunkType: types.ChunkTypeText, Content: oldB.Content, Metadata: metadataB},
	}
	changedB := oldB
	changedB.Content = "道具名称 + 数量"
	added := recordChunk("背包", "新增", "新规则")

	plan := planStableRecordReuse(existing, []types.ParsedChunk{oldA, changedB, added})

	require.True(t, plan.Usable)
	require.Equal(t, []string{"a"}, []string{plan.Reused[0].ID})
	require.Len(t, plan.Changed, 2)
	require.Equal(t, "道具名称 + 数量", plan.Changed[0].Content)
	require.Equal(t, "新规则", plan.Changed[1].Content)
	require.Empty(t, plan.RemovedIDs)
}

func TestStableRecordPlanRejectsAmbiguousOrOverlappingChunks(t *testing.T) {
	ambiguous := types.ParsedChunk{Content: "跨行", SourceLocators: types.SourceLocators{{
		Sheet: "返利", SourceID: "活动", RowStart: 2, RowEnd: 4,
	}}}
	require.False(t, planStableRecordReuse(nil, []types.ParsedChunk{ambiguous}).Usable)

	duplicate := recordChunk("返利", "5229658", "4362")
	metadata, ok := recordMetadata(duplicate.SourceLocators, duplicate.Content, "")
	require.True(t, ok)
	existing := []*types.Chunk{{ID: "1", ChunkType: types.ChunkTypeText, Metadata: metadata}, {ID: "2", ChunkType: types.ChunkTypeText, Metadata: metadata}}
	require.False(t, planStableRecordReuse(existing, []types.ParsedChunk{duplicate}).Usable)
}

func TestStableRecordPlanRemovesDeletedRecordOnly(t *testing.T) {
	kept := recordChunk("返利", "甲", "1")
	deleted := recordChunk("返利", "乙", "2")
	keptMeta, _ := recordMetadata(kept.SourceLocators, kept.Content, "")
	deletedMeta, _ := recordMetadata(deleted.SourceLocators, deleted.Content, "")
	plan := planStableRecordReuse([]*types.Chunk{
		{ID: "kept", ChunkType: types.ChunkTypeText, Metadata: keptMeta},
		{ID: "deleted", ChunkType: types.ChunkTypeText, Metadata: deletedMeta},
	}, []types.ParsedChunk{kept})
	require.True(t, plan.Usable)
	require.Equal(t, []string{"deleted"}, plan.RemovedIDs)
	require.Equal(t, "kept", plan.Reused[0].ID)
}
