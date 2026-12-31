package service

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func newFAQResumeFixture(t *testing.T, lite bool) (*faqWriteFixture, *faqBatchIndexHook) {
	t.Helper()
	f := newFAQWriteFixture(t)
	db, err := f.db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	require.NoError(t, f.db.AutoMigrate(&types.Tenant{}, &types.KnowledgeTagRelation{}))
	// The test engine estimates 27 bytes per creation batch. Only the first fits.
	require.NoError(t, f.db.Create(&types.Tenant{ID: 7, StorageQuota: 27}).Error)
	f.svc.tenantRepo = repository.NewTenantRepository(f.db)
	if !lite {
		f.svc.redisClient = redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
		t.Cleanup(func() { require.NoError(t, f.svc.redisClient.Close()) })
	}
	f.svc.modelService = parentChildModelService{embedder: &deterministicTestEmbedder{id: "faq", dims: 1}}
	engine := &faqBatchIndexHook{onIndex: func() error { return nil }}
	f.svc.retrieveEngine = &fakeFanoutRegistry{
		byStore: map[string]interfaces.RetrieveEngineService{*f.kb.VectorStoreID: engine},
	}
	f.svc.chunkService = &chunkService{
		chunkRepository: f.chunks, knowledgeRepo: f.svc.repo, kbRepository: &imageReaderKBRepo{kb: f.kb},
	}
	f.svc.fileSvc = &countingFileService{}
	var existing types.Chunk
	require.NoError(t, f.db.First(&existing, "id = ?", "one").Error)
	require.NoError(t, existing.SetFAQMetadata(&types.FAQChunkMetadata{
		StandardQuestion: "existing question", Answers: []string{"old answer"}, AnswerStrategy: types.AnswerStrategyAll,
	}))
	existing.Status = int(types.ChunkStatusIndexed)
	require.NoError(t, f.db.Save(&existing).Error)
	return f, engine
}

func faqImport5957Entries() []types.FAQEntryPayload {
	entries := make([]types.FAQEntryPayload, 0, 52)
	for i := 0; i < 51; i++ {
		entries = append(entries, types.FAQEntryPayload{
			StandardQuestion: fmt.Sprintf("new question %02d", i),
			Answers:          []string{fmt.Sprintf("answer %02d", i)}, TagID: 11,
		})
	}
	return append(entries, types.FAQEntryPayload{
		StandardQuestion: "existing question", Answers: []string{"updated answer"}, TagID: 11,
	})
}

func faqResumePayload(entries []types.FAQEntryPayload) types.FAQImportPayload {
	return types.FAQImportPayload{
		TenantID: 7, KBID: "kb", KnowledgeID: "faq", TaskID: "resume-5957", InstanceID: "instance-1",
		Mode: types.FAQBatchModeAppend, Entries: entries,
	}
}

func faqResumeAttempt(
	t *testing.T, f *faqWriteFixture, p types.FAQImportPayload, retry int, wantErr string,
) *types.FAQImportProgress {
	t.Helper()
	if retry == 0 {
		require.NoError(t, f.svc.setRunningFAQImportInfo(f.ctx, p.KBID, &runningFAQImportInfo{
			TaskID: p.TaskID, InstanceID: p.InstanceID,
		}))
	}
	ctx := types.WithTaskRetryMetadata(f.ctx, retry, 5)
	err := f.svc.ProcessFAQImport(ctx, asynq.NewTask(types.TypeFAQImport, mustWriteJSON(t, p)))
	if wantErr == "" {
		require.NoError(t, err)
	} else {
		require.ErrorContains(t, err, wantErr)
		require.NotErrorIs(t, err, asynq.SkipRetry)
	}
	progress, err := f.svc.GetFAQImportProgress(f.ctx, p.TaskID)
	require.NoError(t, err)
	return progress
}

// #5957: row 52 is merged before the first 50 creates. The failed second batch
// must be retried even though the worker has processed 51 rows.
func TestFAQImportResumeDoesNotSkipEntryAfterOutOfOrderMerge(t *testing.T) {
	for _, variant := range []string{"redis", "lite", "legacy"} {
		t.Run(variant, func(t *testing.T) {
			f, engine := newFAQResumeFixture(t, variant == "lite")
			p := faqResumePayload(faqImport5957Entries())
			before := faqResumeAttempt(t, f, p, 0, "Storage quota exceeded")
			require.Len(t, engine.retired, 2) // the old index and rolled-back second batch
			require.Equal(t, types.FAQImportStatusProcessing, before.Status)
			require.Equal(t, 51, before.Processed)
			require.Len(t, before.SuccessEntries, 51)
			require.Equal(t, 51, before.SuccessEntries[0].Index)
			require.Equal(t, 1, before.MergedCount)
			if variant == "legacy" {
				// A pre-fix Redis checkpoint contained validation and counts only.
				before.SuccessEntries = nil
				before.MergedCount = 0
				before.MergeDetails = nil
				require.NoError(t, f.svc.saveFAQImportProgress(f.ctx, before))
			}
			require.NoError(t, f.db.Model(&types.Tenant{}).Where("id = 7").Update("storage_quota", 54).Error)
			after := faqResumeAttempt(t, f, p, 1, "")
			require.Equal(t, types.FAQImportStatusCompleted, after.Status)
			require.Equal(t, 52, after.Processed)
			require.Equal(t, 52, after.SuccessCount)
			require.Equal(t, 51, after.AddedCount)
			require.Equal(t, 1, after.MergedCount)
			require.Zero(t, after.SkippedCount)
			require.Len(t, after.SuccessEntries, 52)
			lock, err := f.svc.getRunningFAQImportInfo(f.ctx, p.KBID)
			require.NoError(t, err)
			require.Nil(t, lock)
			for _, entry := range after.SuccessEntries {
				require.Equal(t, p.Entries[entry.Index].StandardQuestion, entry.StandardQuestion)
			}
			var chunks []types.Chunk
			require.NoError(t, f.db.Where("knowledge_id = ?", "faq").Find(&chunks).Error)
			require.Len(t, chunks, 52)
			answers := map[string][]string{}
			for _, chunk := range chunks {
				require.Equal(t, int(types.ChunkStatusIndexed), chunk.Status)
				m, err := chunk.FAQMetadata()
				require.NoError(t, err)
				answers[m.StandardQuestion] = m.Answers
			}
			for _, entry := range p.Entries {
				require.Equal(t, entry.Answers, answers[entry.StandardQuestion])
			}
			if variant != "legacy" {
				require.Len(t, engine.retired, 2, "checkpointed merges should not run twice")
			}
		})
	}
}

func TestFAQImportResumeKeepsValidationAndOriginalIndices(t *testing.T) {
	f, _ := newFAQResumeFixture(t, false)
	entries := faqImport5957Entries()
	entries[50].SimilarQuestions = []string{"new question 01", "ok"}
	entries[50].NegativeQuestions = []string{"ok", "negative"}
	p := faqResumePayload(append([]types.FAQEntryPayload{{}}, entries...))
	first := faqResumeAttempt(t, f, p, 0, "Storage quota exceeded")
	require.Equal(t, 52, first.Processed)
	second := faqResumeAttempt(t, f, p, 1, "Storage quota exceeded")
	require.Equal(t, first.SuccessEntries, second.SuccessEntries)
	require.Equal(t, first.ValidEntryIndices, second.ValidEntryIndices)
	require.Equal(t, []int{52}, second.MergeEntryIndices)
	require.NoError(t, f.db.Model(&types.Tenant{}).Where("id = 7").Update("storage_quota", 54).Error)
	final := faqResumeAttempt(t, f, p, 2, "")
	require.Equal(t, 1, final.FailedCount)
	require.Equal(t, 1, final.PartialFailedCount)
	require.Equal(t, 51, final.SuccessCount)
	require.Equal(t, 52, final.MergeDetails[0].Index)
	require.Len(t, final.SuccessEntries, 52)
	require.Equal(t, 51, final.SuccessEntries[51].Index)
	var chunk types.Chunk
	require.NoError(t, f.db.First(&chunk, "seq_id = ?", final.SuccessEntries[51].SeqID).Error)
	meta, err := chunk.FAQMetadata()
	require.NoError(t, err)
	require.Equal(t, []string{"ok"}, meta.SimilarQuestions)
	require.Equal(t, []string{"negative"}, meta.NegativeQuestions)
}

func TestFAQImportResumeCompletedRedelivery(t *testing.T) {
	f, _ := newFAQResumeFixture(t, false)
	p := faqResumePayload(faqImport5957Entries()[:1])
	first := faqResumeAttempt(t, f, p, 0, "")
	require.Equal(t, types.FAQImportStatusCompleted, first.Status)
	// The staged file would have been removed on the first completion.
	p.Entries = nil
	p.EntryCount = 1
	p.EntriesURL = "already-removed"
	f.svc.fileSvc = &faqEntryLoadFiles{downloadErr: errors.New("deleted")}
	require.Equal(t, first, faqResumeAttempt(t, f, p, 1, ""))
}

// An unchanged row at the end is counted before any create batch. A legacy
// count of 51 cannot tell us that row 50 is still missing.
func TestFAQImportResumeReplaceRetainsEarlierBatches(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprintf("legacy=%t", legacy), func(t *testing.T) {
			f, _ := newFAQResumeFixture(t, false)
			p := faqResumePayload(faqImport5957Entries())
			p.Mode = types.FAQBatchModeReplace
			p.Entries[51].Answers = []string{"old answer"}
			first := faqResumeAttempt(t, f, p, 0, "Storage quota exceeded")
			require.Equal(t, 51, first.Processed)
			require.Len(t, first.SuccessEntries, 50)
			var prior []string
			require.NoError(t, f.db.Model(&types.Chunk{}).Where("knowledge_id = ?", "faq").Pluck("id", &prior).Error)
			require.Len(t, prior, 51)
			require.Contains(t, prior, "one")
			if legacy {
				first.SuccessEntries = nil
				first.SkippedCount = 0
				require.NoError(t, f.svc.saveFAQImportProgress(f.ctx, first))
			}
			require.NoError(t, f.db.Model(&types.Tenant{}).Where("id = 7").Update("storage_quota", 54).Error)
			final := faqResumeAttempt(t, f, p, 1, "")
			require.Equal(t, 52, final.Processed)
			require.Zero(t, final.MergedCount)
			if !legacy {
				require.Len(t, final.SuccessEntries, 51)
				require.Equal(t, 1, final.SkippedCount)
				require.Equal(t, 51, final.AddedCount)
			}
			var stored []types.Chunk
			require.NoError(t, f.db.Where("knowledge_id = ?", "faq").Find(&stored).Error)
			require.Len(t, stored, 52)
			ids := make([]string, 0, len(stored))
			for _, chunk := range stored {
				require.Equal(t, int(types.ChunkStatusIndexed), chunk.Status)
				ids = append(ids, chunk.ID)
			}
			require.Subset(t, ids, prior)
		})
	}
}

func TestFAQImportResumeMergeBatches(t *testing.T) {
	f, engine := newFAQResumeFixture(t, false)
	entries := faqImport5957Entries()[:51]
	for i, entry := range entries {
		c := &types.Chunk{
			ID: fmt.Sprintf("old-%d", i), SeqID: int64(10 + i), TenantID: 7,
			KnowledgeID: "faq", KnowledgeBaseID: f.kb.ID,
			ChunkType: types.ChunkTypeFAQ, TagID: "tag", Status: int(types.ChunkStatusIndexed), IsEnabled: true,
		}
		require.NoError(t, c.SetFAQMetadata(&types.FAQChunkMetadata{
			StandardQuestion: entry.StandardQuestion, Answers: []string{"before"},
			AnswerStrategy: types.AnswerStrategyAll,
		}))
		require.NoError(t, f.db.Create(c).Error)
	}
	calls := 0
	engine.onIndex = func() error {
		calls++
		if calls == 2 {
			return errors.New("second merge index unavailable")
		}
		return nil
	}
	p := faqResumePayload(entries)
	first := faqResumeAttempt(t, f, p, 0, "second merge index unavailable")
	require.Equal(t, 50, first.Processed)
	require.Equal(t, 50, first.MergedCount)
	require.Len(t, first.MergeDetails, 50)
	require.Len(t, first.SuccessEntries, 50)
	final := faqResumeAttempt(t, f, p, 1, "")
	require.Equal(t, 3, calls)
	require.Len(t, engine.indexed, 1)
	require.Equal(t, "old-50", engine.indexed[0].ChunkID)
	require.Equal(t, 51, final.MergedCount)
	require.Zero(t, final.AddedCount)
	require.Len(t, final.MergeDetails, 51)
	require.Len(t, final.SuccessEntries, 51)
}
