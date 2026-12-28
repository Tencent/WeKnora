package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

// faqRetryFlakyEngine fails BatchIndex once on the second batch of a run, so a
// replace import can be interrupted after its first batch succeeded.
type faqRetryFlakyEngine struct {
	parentChildRetrieveEngine
	calls      int
	failOnce   bool
	indexedIDs []string
	retired    []string
}

func (e *faqRetryFlakyEngine) BatchIndex(
	ctx context.Context, model embedding.Embedder, infos []*types.IndexInfo, kinds []types.RetrieverType,
) error {
	e.calls++
	if e.calls == 2 && !e.failOnce {
		e.failOnce = true
		return errors.New("embedding temporarily unavailable")
	}
	if err := e.parentChildRetrieveEngine.BatchIndex(ctx, model, infos, kinds); err != nil {
		return err
	}
	for _, info := range infos {
		e.indexedIDs = append(e.indexedIDs, info.ChunkID)
	}
	return nil
}

func (e *faqRetryFlakyEngine) DeleteByChunkIDList(_ context.Context, ids []string, _ int, _ string) error {
	e.retired = append(e.retired, ids...)
	return nil
}

// TestFAQReplaceRetryAfterSecondBatchFailure covers a replace import whose
// progress checkpoint contains skipped (unchanged) entries. The retry must
// not treat that count as a position in the valid-entry list.
func TestFAQReplaceRetryAfterSecondBatchFailure(t *testing.T) {
	f := newFAQWriteFixture(t)
	sqlDB, err := f.db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, f.db.Where("id = ?", "one").Delete(&types.Chunk{}).Error)

	// 51 entries will change, the last one stays unchanged: the replace planner
	// reports one skipped entry and imports the changed ones in two batches.
	const changedCount = faqImportBatchSize + 1
	baseEntries := make([]types.FAQEntryPayload, 0, changedCount+1)
	for i := 0; i < changedCount+1; i++ {
		baseEntries = append(baseEntries, types.FAQEntryPayload{
			StandardQuestion: fmt.Sprintf("q%02d", i),
			Answers:          []string{fmt.Sprintf("a%02d", i)},
			TagID:            11,
		})
	}
	for i, entry := range baseEntries {
		meta, err := sanitizeFAQEntryPayload(&entry)
		require.NoError(t, err)
		chunk := &types.Chunk{
			ID:              fmt.Sprintf("old-%02d", i),
			TenantID:        7,
			KnowledgeID:     "faq",
			KnowledgeBaseID: "kb",
			ChunkType:       types.ChunkTypeFAQ,
			TagID:           "tag",
			IsEnabled:       true,
			Flags:           types.ChunkFlagRecommended,
			Status:          int(types.ChunkStatusIndexed),
			Content:         meta.StandardQuestion,
		}
		require.NoError(t, chunk.SetFAQMetadata(meta))
		require.NoError(t, f.db.Create(chunk).Error)
	}

	engine := &faqRetryFlakyEngine{}
	f.svc.retrieveEngine = &fakeFanoutRegistry{
		byStore: map[string]interfaces.RetrieveEngineService{*f.kb.VectorStoreID: engine},
	}
	f.svc.modelService = parentChildModelService{embedder: parentChildEmbedder{}}
	f.svc.chunkService = &chunkService{
		chunkRepository: f.chunks, knowledgeRepo: f.svc.repo,
		kbRepository: &imageReaderKBRepo{kb: f.kb},
	}
	f.svc.tenantRepo = &processSyncTenantRepo{tenant: &types.Tenant{ID: 7}}
	f.svc.fileSvc = &faqEntryLoadFiles{}

	entries := make([]types.FAQEntryPayload, len(baseEntries))
	copy(entries, baseEntries)
	for i := 0; i < changedCount; i++ {
		entries[i].Answers = []string{fmt.Sprintf("a%02d-updated", i)}
	}
	entriesBytes, err := json.Marshal(entries)
	require.NoError(t, err)
	entriesPath := filepath.Join(t.TempDir(), "entries.json")
	require.NoError(t, os.WriteFile(entriesPath, entriesBytes, 0o600))

	payload := types.FAQImportPayload{
		TenantID: 7, KBID: "kb", KnowledgeID: "faq", TaskID: "replace-retry",
		InstanceID: "inst-1", EnqueuedAt: 100, Mode: types.FAQBatchModeReplace,
		EntriesURL: entriesPath, EntryCount: len(entries),
	}
	task := asynq.NewTask(types.TypeFAQImport, mustWriteJSON(t, payload))
	require.NoError(t, f.svc.saveFAQImportProgress(f.ctx, &types.FAQImportProgress{
		TaskID: payload.TaskID, KBID: payload.KBID, KnowledgeID: payload.KnowledgeID,
		Status: types.FAQImportStatusPending, Total: len(entries),
	}))
	require.NoError(t, f.svc.setRunningFAQImportInfo(f.ctx, payload.KBID, &runningFAQImportInfo{
		TaskID: payload.TaskID, InstanceID: payload.InstanceID, EnqueuedAt: payload.EnqueuedAt,
	}))

	// First delivery: batch 1 succeeds, batch 2 fails in embedding.
	firstCtx := types.WithTaskRetryMetadata(f.ctx, 0, 3)
	require.Error(t, f.svc.ProcessFAQImport(firstCtx, task))
	checkpoint, err := f.svc.GetFAQImportProgress(f.ctx, payload.TaskID)
	require.NoError(t, err)
	require.Equal(t, faqImportBatchSize+1, checkpoint.Processed,
		"checkpoint includes the skipped entry, so it is not a valid-entry position")

	// Retry: the whole replace list must be planned again so the missing
	// changed entry is imported while already imported batches are skipped.
	retryCtx := types.WithTaskRetryMetadata(f.ctx, 1, 3)
	require.NoError(t, f.svc.ProcessFAQImport(retryCtx, task))
	final, err := f.svc.GetFAQImportProgress(f.ctx, payload.TaskID)
	require.NoError(t, err)
	require.Equal(t, types.FAQImportStatusCompleted, final.Status)
	require.Equal(t, len(entries), final.Processed)

	var chunks []types.Chunk
	require.NoError(t, f.db.Where("knowledge_id = ?", "faq").Order("seq_id").Find(&chunks).Error)
	require.Len(t, chunks, len(entries), "no entry may be lost by the retry")
	byQuestion := make(map[string]string, len(chunks))
	idByQuestion := make(map[string]string, len(chunks))
	for _, chunk := range chunks {
		meta, err := chunk.FAQMetadata()
		require.NoError(t, err)
		require.NotNil(t, meta)
		byQuestion[meta.StandardQuestion] = meta.Answers[0]
		idByQuestion[meta.StandardQuestion] = chunk.ID
	}
	for i, entry := range entries {
		require.Equal(t, entry.Answers[0], byQuestion[entry.StandardQuestion],
			"entry %d must have the imported content", i)
	}
	require.Equal(t, fmt.Sprintf("old-%02d", changedCount), idByQuestion[baseEntries[changedCount].StandardQuestion],
		"unchanged entry must keep its ID")
	require.Len(t, engine.indexedIDs, changedCount,
		"already imported batches must be skipped instead of reindexed")
}
