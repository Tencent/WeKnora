package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type faqReplaceIndexSpy struct {
	interfaces.RetrieveEngineService
	indexed    int
	deleted    int
	indexedIDs []string
	deletedIDs []string
}

func (e *faqReplaceIndexSpy) EngineType() types.RetrieverEngineType {
	return types.PostgresRetrieverEngineType
}

func (e *faqReplaceIndexSpy) Support() []types.RetrieverType {
	return []types.RetrieverType{types.VectorRetrieverType}
}

func (e *faqReplaceIndexSpy) DeleteByKnowledgeIDList(
	context.Context, []string, int, string,
) error {
	return nil
}

func (e *faqReplaceIndexSpy) EstimateStorageSize(
	context.Context, embedding.Embedder, []*types.IndexInfo, []types.RetrieverType,
) int64 {
	return 0
}

func (e *faqReplaceIndexSpy) DeleteByChunkIDList(
	_ context.Context, chunkIDs []string, _ int, _ string,
) error {
	e.deleted++
	e.deletedIDs = append(e.deletedIDs, chunkIDs...)
	return nil
}

func (e *faqReplaceIndexSpy) BatchIndex(
	_ context.Context,
	_ embedding.Embedder,
	infos []*types.IndexInfo,
	_ []types.RetrieverType,
) error {
	e.indexed++
	for _, info := range infos {
		e.indexedIDs = append(e.indexedIDs, info.ChunkID)
	}
	return nil
}

func TestFAQReplaceImportKeepsUnchangedTaggedEntry(t *testing.T) {
	f := newFAQWriteFixture(t)
	sqlDB, err := f.db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, f.db.Unscoped().Where("id IN ?", []string{"one", "two"}).Delete(&types.Chunk{}).Error)

	engine := &faqReplaceIndexSpy{}
	f.svc.retrieveEngine = &fakeFanoutRegistry{
		byStore: map[string]interfaces.RetrieveEngineService{*f.kb.VectorStoreID: engine},
	}
	f.svc.modelService = parentChildModelService{embedder: parentChildEmbedder{}}
	f.svc.chunkService = &chunkService{
		chunkRepository: f.chunks, knowledgeRepo: f.svc.repo,
		kbRepository: &imageReaderKBRepo{kb: f.kb},
	}

	newPayload := func(answer string) *types.FAQBatchUpsertPayload {
		return &types.FAQBatchUpsertPayload{
			Mode: types.FAQBatchModeReplace,
			Entries: []types.FAQEntryPayload{{
				StandardQuestion: "How do I reset my password?",
				Answers:          []string{answer},
				TagID:            11,
			}},
		}
	}
	runImport := func(taskID string, payload *types.FAQBatchUpsertPayload) *types.FAQImportProgress {
		progress := &types.FAQImportProgress{TaskID: taskID, KBID: f.kb.ID}
		require.NoError(t, f.svc.executeFAQImport(
			f.ctx, taskID, f.kb.ID, payload, f.kb.TenantID, 0, progress))
		return progress
	}
	loadChunks := func() []types.Chunk {
		var saved []types.Chunk
		require.NoError(t, f.db.Where("knowledge_id = ?", "faq").Order("seq_id").Find(&saved).Error)
		return saved
	}

	runImport("replace-first", newPayload("Use the reset link."))
	first := loadChunks()
	require.Len(t, first, 1)
	require.Equal(t, 1, engine.indexed, "first import must index the new entry")
	require.Zero(t, engine.deleted)

	// Repeating an unchanged replace import must keep the existing chunk and
	// must not schedule its index for deletion/rebuild.
	runImport("replace-identical", newPayload("Use the reset link."))
	second := loadChunks()
	require.Len(t, second, 1)
	require.Equal(t, first[0].ID, second[0].ID, "unchanged entry must keep its ID")
	require.Equal(t, "tag", second[0].TagID)
	require.Equal(t, 1, engine.indexed, "unchanged entry must not be reindexed")
	require.Zero(t, engine.deleted, "unchanged entry must not delete its index")

	// A real content change must still replace the entry.
	runImport("replace-changed", newPayload("Use the account recovery page."))
	third := loadChunks()
	require.Len(t, third, 1)
	require.NotEqual(t, first[0].ID, third[0].ID, "changed entry must be replaced")
	require.Equal(t, 2, engine.indexed, "changed entry must be reindexed")
	require.Equal(t, 1, engine.deleted, "changed entry must delete its old index")

	// Entries absent from the input must still be removed.
	runImport("replace-empty", &types.FAQBatchUpsertPayload{Mode: types.FAQBatchModeReplace})
	require.Empty(t, loadChunks(), "absent entries must be deleted")
	require.Equal(t, 2, engine.deleted)
}
