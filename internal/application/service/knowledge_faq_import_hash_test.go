package service

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestFAQExistingChunkMatchHash(t *testing.T) {
	meta := &types.FAQChunkMetadata{
		StandardQuestion: "如何重置设备",
		Answers:          []string{"先打开设置,然后点击重置"},
	}
	metaJSON, err := json.Marshal(meta)
	require.NoError(t, err)

	currentHash := types.CalculateFAQContentHash(meta)
	legacyHash := types.CalculateLegacyFAQContentHash(meta)
	require.NotEqual(t, currentHash, legacyHash)

	newHashSet := map[string]bool{currentHash: true}

	t.Run("legacy-format stored hash matches via recompute", func(t *testing.T) {
		chunk := &types.Chunk{ContentHash: legacyHash, Metadata: types.JSON(metaJSON)}
		matchHash, ok := faqExistingChunkMatchHash(chunk, newHashSet)
		require.True(t, ok)
		require.Equal(t, currentHash, matchHash)
	})

	t.Run("current-format stored hash matches directly", func(t *testing.T) {
		chunk := &types.Chunk{ContentHash: currentHash, Metadata: types.JSON(metaJSON)}
		matchHash, ok := faqExistingChunkMatchHash(chunk, newHashSet)
		require.True(t, ok)
		require.Equal(t, currentHash, matchHash)
	})

	t.Run("content not in batch does not match", func(t *testing.T) {
		chunk := &types.Chunk{ContentHash: legacyHash, Metadata: types.JSON(metaJSON)}
		_, ok := faqExistingChunkMatchHash(chunk, map[string]bool{"other-hash": true})
		require.False(t, ok)
	})

	t.Run("empty stored hash does not match", func(t *testing.T) {
		chunk := &types.Chunk{ContentHash: "", Metadata: types.JSON(metaJSON)}
		_, ok := faqExistingChunkMatchHash(chunk, newHashSet)
		require.False(t, ok)
	})

	t.Run("unparsable metadata falls back to stored hash", func(t *testing.T) {
		chunk := &types.Chunk{ContentHash: currentHash, Metadata: types.JSON("not-json")}
		matchHash, ok := faqExistingChunkMatchHash(chunk, newHashSet)
		require.True(t, ok)
		require.Equal(t, currentHash, matchHash)
	})

	t.Run("nil chunk does not match", func(t *testing.T) {
		_, ok := faqExistingChunkMatchHash(nil, newHashSet)
		require.False(t, ok)
	})
}

// 上游 #7066 回归：append 合并路径的内容未变判定。存量 chunk 的
// ContentHash 由旧版本以分隔符编码写入（且该查询不加载 content_hash 列），
// 判定必须按当前编码对两侧 metadata 分别重算，不得依赖存量 hash 的编码
// 格式。
func TestFAQAppendMergeContentUnchangedJudgement(t *testing.T) {
	const stdQ = "如何重置设备"
	existingMeta := &types.FAQChunkMetadata{
		StandardQuestion: stdQ,
		Answers:          []string{"先打开设置", "然后点击重置"},
		AnswerStrategy:   types.AnswerStrategyAll,
		Version:          1,
		Source:           "faq",
	}
	existingJSON, err := json.Marshal(existingMeta)
	require.NoError(t, err)
	legacyHash := types.CalculateLegacyFAQContentHash(existingMeta)

	setExisting := func(t *testing.T, f *faqWriteFixture) {
		t.Helper()
		require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "one").Updates(map[string]any{
			"metadata":     types.JSON(existingJSON),
			"content_hash": legacyHash,
			"status":       int(types.ChunkStatusIndexed),
		}).Error)
	}
	entry := func(answers ...string) types.FAQEntryPayload {
		return types.FAQEntryPayload{
			StandardQuestion:  stdQ,
			SimilarQuestions:  []string{},
			NegativeQuestions: []string{},
			Answers:           answers,
		}
	}

	t.Run("unchanged content with legacy stored hash still skips", func(t *testing.T) {
		f := newFAQWriteFixture(t)
		setExisting(t, f)
		// 内容未变（存量 hash 为旧格式）：按 metadata 重算后仍应命中 skip，
		// hash 算法切换不得把内容未变的存量 FAQ 当作需重建的变更。
		newEntries, mergeOps, skipped, err := f.svc.calculateAppendOperations(
			f.ctx, 7, "kb", []types.FAQEntryPayload{entry("先打开设置", "然后点击重置")})
		require.NoError(t, err)
		require.Empty(t, newEntries)
		require.Empty(t, mergeOps)
		require.Equal(t, 1, skipped)
	})

	t.Run("legacy collision pair must not skip answer update", func(t *testing.T) {
		f := newFAQWriteFixture(t)
		setExisting(t, f)
		// 新导入答案与存量内容属同一 legacy 碰撞对（两者旧编码 hash 相同）：
		// 不能拿新内容的 legacy hash 对照存量 hash 判断未变，否则实际改了
		// 答案会被误判为未变而跳过——正是 #7066 要修的缺陷。
		newEntries, mergeOps, skipped, err := f.svc.calculateAppendOperations(
			f.ctx, 7, "kb", []types.FAQEntryPayload{entry("先打开设置,然后点击重置")})
		require.NoError(t, err)
		require.Empty(t, newEntries)
		require.Equal(t, 0, skipped)
		require.Len(t, mergeOps, 1)
		require.True(t, mergeOps[0].Detail.AnswerChanged)
	})
}
