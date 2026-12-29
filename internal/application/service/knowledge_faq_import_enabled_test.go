package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type faqBatchIndexHook struct {
	parentChildRetrieveEngine
	onIndex func() error
	retired []string
}

func (*faqBatchIndexHook) EstimateStorageSize(
	context.Context, embedding.Embedder, []*types.IndexInfo, []types.RetrieverType,
) int64 {
	return 27
}

func (e *faqBatchIndexHook) BatchIndex(
	ctx context.Context, model embedding.Embedder, infos []*types.IndexInfo, kinds []types.RetrieverType,
) error {
	if err := e.parentChildRetrieveEngine.BatchIndex(ctx, model, infos, kinds); err != nil {
		return err
	}
	return e.onIndex()
}

func (e *faqBatchIndexHook) DeleteByChunkIDList(_ context.Context, ids []string, _ int, _ string) error {
	e.retired = append(e.retired, ids...)
	return nil
}

func TestFAQImportCommitsOnlyToLiveDocument(t *testing.T) {
	for _, state := range []string{"live", "concurrent_update", "deleted", "deleting"} {
		t.Run(state, func(t *testing.T) {
			f := newFAQWriteFixture(t)
			sqlDB, err := f.db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
			require.NoError(t, f.db.AutoMigrate(&types.Tenant{}))
			require.NoError(t, f.db.Create(&types.Tenant{ID: 7}).Error)
			f.svc.tenantRepo = repository.NewTenantRepository(f.db)
			engine := &faqBatchIndexHook{onIndex: func() error {
				switch state {
				case "concurrent_update":
					return f.db.Model(&types.Knowledge{}).Where("id = ?", "faq").Updates(map[string]any{
						"storage_size": 10,
						"updated_at":   time.Now().UTC().Add(time.Second).Truncate(time.Microsecond),
					}).Error
				case "deleted":
					return f.db.Where("id = ?", "faq").Delete(&types.Knowledge{}).Error
				case "deleting":
					return f.db.Model(&types.Knowledge{}).Where("id = ?", "faq").
						UpdateColumn("parse_status", types.ParseStatusDeleting).Error
				}
				return nil
			}}
			f.svc.retrieveEngine = &fakeFanoutRegistry{
				byStore: map[string]interfaces.RetrieveEngineService{*f.kb.VectorStoreID: engine},
			}
			f.svc.modelService = parentChildModelService{embedder: parentChildEmbedder{}}
			f.svc.chunkService = &chunkService{
				chunkRepository: f.chunks, knowledgeRepo: f.svc.repo,
				kbRepository: &imageReaderKBRepo{kb: f.kb},
			}
			progress := &types.FAQImportProgress{TaskID: "import", KBID: f.kb.ID, KnowledgeID: "faq"}
			processErr := f.svc.executeFAQImport(f.ctx, progress.TaskID, f.kb.ID, &types.FAQBatchUpsertPayload{
				Mode:    types.FAQBatchModeAppend,
				Entries: []types.FAQEntryPayload{{StandardQuestion: "new FAQ", Answers: []string{"answer"}, TagID: 11}},
			}, f.kb.TenantID, nil, progress)
			require.Len(t, engine.indexed, 1)
			var tenant types.Tenant
			require.NoError(t, f.db.First(&tenant, 7).Error)
			doc, err := f.svc.repo.GetKnowledgeByID(f.ctx, 7, "faq")
			if state == "live" || state == "concurrent_update" {
				require.NoError(t, processErr)
				require.NoError(t, err)
				require.Equal(t, int64(27), tenant.StorageUsed)
				wantStorage := int64(27)
				if state == "concurrent_update" {
					wantStorage = 37
				}
				require.Equal(t, wantStorage, doc.StorageSize)
				require.Empty(t, engine.retired)
				return
			}
			require.ErrorIs(t, processErr, repository.ErrKnowledgeNotFound)
			require.Zero(t, tenant.StorageUsed)
			if state == "deleted" {
				require.ErrorIs(t, err, repository.ErrKnowledgeNotFound)
			} else {
				require.NoError(t, err)
				require.Equal(t, types.ParseStatusDeleting, doc.ParseStatus)
				require.Zero(t, doc.StorageSize)
			}
			require.Equal(t, []string{engine.indexed[0].ChunkID}, engine.retired)
			_, err = f.chunks.GetChunkByID(f.ctx, 7, engine.retired[0])
			require.ErrorIs(t, err, repository.ErrChunkNotFound)
			_, err = f.chunks.GetChunkByID(f.ctx, 7, "one")
			require.NoError(t, err)
		})
	}
}

func TestFAQImportPreservesEnabledStateInStorageAndIndex(t *testing.T) {
	for _, mode := range []string{types.FAQBatchModeAppend, types.FAQBatchModeReplace} {
		t.Run(mode, func(t *testing.T) {
			f := newFAQWriteFixture(t)
			sqlDB, err := f.db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
			// Keep the real FAQ container and tag, but start with no FAQ entries.
			require.NoError(t, f.db.Where("id = ?", "one").Delete(&types.Chunk{}).Error)
			engine := &parentChildRetrieveEngine{}
			f.svc.retrieveEngine = &fakeFanoutRegistry{
				byStore: map[string]interfaces.RetrieveEngineService{*f.kb.VectorStoreID: engine},
			}
			f.svc.modelService = parentChildModelService{embedder: parentChildEmbedder{}}
			f.svc.chunkService = &chunkService{
				chunkRepository: f.chunks, knowledgeRepo: f.svc.repo,
				kbRepository: &imageReaderKBRepo{kb: f.kb},
			}
			enabled, disabled := true, false
			entries := []types.FAQEntryPayload{
				{
					StandardQuestion: "enabled FAQ", Answers: []string{"enabled answer"},
					TagID: 11, IsEnabled: &enabled,
				},
				{
					StandardQuestion: "disabled FAQ", Answers: []string{"disabled answer"},
					TagID: 11, IsEnabled: &disabled,
				},
				{StandardQuestion: "default FAQ", Answers: []string{"default answer"}, TagID: 11},
			}
			progress := &types.FAQImportProgress{TaskID: "enabled-import", KBID: f.kb.ID, KnowledgeID: "faq"}
			require.NoError(t, f.svc.executeFAQImport(f.ctx, progress.TaskID, f.kb.ID,
				&types.FAQBatchUpsertPayload{Mode: mode, Entries: entries}, f.kb.TenantID, nil, progress))
			var saved []types.Chunk
			require.NoError(t, f.db.Where("knowledge_id = ?", "faq").Order("seq_id").Find(&saved).Error)
			require.Len(t, saved, 3)
			require.Len(t, engine.indexed, 3)
			require.Len(t, progress.SuccessEntries, 3)
			// Index deduplication uses a map, so match by identity rather than slice order.
			indexedByChunkID := make(map[string]*types.IndexInfo, len(engine.indexed))
			for _, info := range engine.indexed {
				require.NotNil(t, info)
				indexedByChunkID[info.ChunkID] = info
			}
			require.Len(t, indexedByChunkID, len(saved))
			for i, wantEnabled := range []bool{true, false, true} {
				meta, err := saved[i].FAQMetadata()
				require.NoError(t, err)
				require.Equal(t, entries[i].StandardQuestion, meta.StandardQuestion)
				require.Equal(t, wantEnabled, saved[i].IsEnabled)
				info, ok := indexedByChunkID[saved[i].ID]
				require.True(t, ok, "chunk %s must be indexed", saved[i].ID)
				require.Equal(t, wantEnabled, info.IsEnabled)
				require.Equal(t, int(types.ChunkStatusIndexed), saved[i].Status)
				require.Equal(t, saved[i].SeqID, progress.SuccessEntries[i].SeqID)
			}
		})
	}
}
