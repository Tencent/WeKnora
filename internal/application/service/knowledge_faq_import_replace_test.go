package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

func TestFAQReplaceReusesUnchangedTaggedEntry(t *testing.T) {
	f := newFAQWriteFixture(t)
	sqlDB, err := f.db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, f.db.AutoMigrate(&types.Tenant{}))
	require.NoError(t, f.db.Create(&types.Tenant{ID: 7}).Error)
	f.svc.tenantRepo = repository.NewTenantRepository(f.db)
	require.NoError(t, f.db.Where("id = ?", "one").Delete(&types.Chunk{}).Error)

	engine := &faqBatchIndexHook{onIndex: func() error { return nil }}
	f.svc.retrieveEngine = &fakeFanoutRegistry{
		byStore: map[string]interfaces.RetrieveEngineService{*f.kb.VectorStoreID: engine},
	}
	f.svc.modelService = parentChildModelService{embedder: parentChildEmbedder{}}
	f.svc.chunkService = &chunkService{
		chunkRepository: f.chunks, knowledgeRepo: f.svc.repo,
		kbRepository: &imageReaderKBRepo{kb: f.kb},
	}

	entries := []types.FAQEntryPayload{
		{StandardQuestion: "q1", Answers: []string{"a1"}, TagID: 11},
		{StandardQuestion: "q2", Answers: []string{"a2"}, TagID: 11},
	}
	progress := &types.FAQImportProgress{TaskID: "replace-1", KBID: f.kb.ID, KnowledgeID: "faq"}
	require.NoError(t, f.svc.executeFAQImport(f.ctx, progress.TaskID, f.kb.ID,
		&types.FAQBatchUpsertPayload{Mode: types.FAQBatchModeReplace, Entries: entries},
		f.kb.TenantID, nil, progress))

	var initial []types.Chunk
	require.NoError(t, f.db.Where("knowledge_id = ?", "faq").Order("seq_id").Find(&initial).Error)
	require.Len(t, initial, 2)
	require.Empty(t, engine.retired)
	q1, q2 := initial[0], initial[1]
	require.Equal(t, "tag", q1.TagID)
	require.Equal(t, "tag", q2.TagID)
	engine.indexed, engine.retired = nil, nil

	// Same input: unchanged entries keep their IDs and no index writes happen.
	progress = &types.FAQImportProgress{TaskID: "replace-2", KBID: f.kb.ID, KnowledgeID: "faq"}
	require.NoError(t, f.svc.executeFAQImport(f.ctx, progress.TaskID, f.kb.ID,
		&types.FAQBatchUpsertPayload{Mode: types.FAQBatchModeReplace, Entries: entries},
		f.kb.TenantID, nil, progress))
	require.Empty(t, engine.retired)
	require.Empty(t, engine.indexed)
	var unchanged []types.Chunk
	require.NoError(t, f.db.Where("knowledge_id = ?", "faq").Order("seq_id").Find(&unchanged).Error)
	require.Len(t, unchanged, 2)
	require.Equal(t, q1.ID, unchanged[0].ID)
	require.Equal(t, q2.ID, unchanged[1].ID)

	// Change q2 only: q1 stays, q2 is replaced and reindexed.
	entries[1].Answers = []string{"a2 changed"}
	progress = &types.FAQImportProgress{TaskID: "replace-3", KBID: f.kb.ID, KnowledgeID: "faq"}
	require.NoError(t, f.svc.executeFAQImport(f.ctx, progress.TaskID, f.kb.ID,
		&types.FAQBatchUpsertPayload{Mode: types.FAQBatchModeReplace, Entries: entries},
		f.kb.TenantID, nil, progress))
	require.Equal(t, []string{q2.ID}, engine.retired)
	require.Len(t, engine.indexed, 1)
	newQ2ID := engine.indexed[0].ChunkID
	require.NotEqual(t, q2.ID, newQ2ID)
	var changed []types.Chunk
	require.NoError(t, f.db.Where("knowledge_id = ?", "faq").Order("seq_id").Find(&changed).Error)
	require.Len(t, changed, 2)
	require.Equal(t, q1.ID, changed[0].ID)
	require.Equal(t, newQ2ID, changed[1].ID)
	engine.indexed, engine.retired = nil, nil

	// Drop q2: q1 remains untouched and the missing entry is removed.
	progress = &types.FAQImportProgress{TaskID: "replace-4", KBID: f.kb.ID, KnowledgeID: "faq"}
	require.NoError(t, f.svc.executeFAQImport(f.ctx, progress.TaskID, f.kb.ID,
		&types.FAQBatchUpsertPayload{Mode: types.FAQBatchModeReplace, Entries: entries[:1]},
		f.kb.TenantID, nil, progress))
	require.Equal(t, []string{newQ2ID}, engine.retired)
	require.Empty(t, engine.indexed)
	var remaining []types.Chunk
	require.NoError(t, f.db.Where("knowledge_id = ?", "faq").Find(&remaining).Error)
	require.Len(t, remaining, 1)
	require.Equal(t, q1.ID, remaining[0].ID)
}
