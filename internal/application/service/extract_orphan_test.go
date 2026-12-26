package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type extractOrphanKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	err       error
	finalized int
}

func (r *extractOrphanKnowledgeRepo) GetKnowledgeByIDOnly(context.Context, string) (*types.Knowledge, error) {
	return nil, r.err
}

func (r *extractOrphanKnowledgeRepo) FinalizeSubtask(context.Context, string, int) (int, bool, error) {
	r.finalized++
	return 0, false, nil
}

type extractOrphanChunkRepo struct {
	interfaces.ChunkRepository
	err   error
	first *types.Chunk
	reads int
}

func (r *extractOrphanChunkRepo) GetChunkByID(context.Context, uint64, string) (*types.Chunk, error) {
	r.reads++
	if r.reads == 1 && r.first != nil {
		return r.first, nil
	}
	return nil, r.err
}

func extractOrphanTask(t *testing.T, knowledgeID string) *asynq.Task {
	t.Helper()
	payload, err := json.Marshal(types.ExtractChunkPayload{TenantID: 7, ChunkID: "c1", KnowledgeID: knowledgeID})
	require.NoError(t, err)
	return asynq.NewTask(types.TypeChunkExtract, payload)
}

func TestChunkExtractHandleSkipsOrphanedTasks(t *testing.T) {
	t.Run("knowledge deleted", func(t *testing.T) {
		repo := &extractOrphanKnowledgeRepo{err: fmt.Errorf("lookup: %w", repository.ErrKnowledgeNotFound)}
		chunks := &extractOrphanChunkRepo{err: repository.ErrChunkNotFound}
		s := &ChunkExtractService{knowledgeRepo: repo, chunkRepo: chunks}
		require.NoError(t, s.Handle(context.Background(), extractOrphanTask(t, "k1")))
		require.Zero(t, chunks.reads)
		require.Equal(t, 1, repo.finalized)
	})
	t.Run("knowledge read failure keeps the slot until the last attempt", func(t *testing.T) {
		boom := errors.New("database unavailable")
		repo := &extractOrphanKnowledgeRepo{err: fmt.Errorf("lookup: %w", boom)}
		chunks := &extractOrphanChunkRepo{err: repository.ErrChunkNotFound}
		s := &ChunkExtractService{knowledgeRepo: repo, chunkRepo: chunks}
		task := extractOrphanTask(t, "k1")
		for retry := 0; retry <= 1; retry++ {
			ctx := types.WithTaskRetryMetadata(context.Background(), retry, 1)
			require.ErrorIs(t, s.Handle(ctx, task), boom)
			require.Zero(t, chunks.reads)
			require.Equal(t, retry, repo.finalized)
		}
	})
	t.Run("missing chunk releases a live document's slot", func(t *testing.T) {
		f := newDocumentWriteFixture(t)
		require.NoError(t, f.db.AutoMigrate(&types.KnowledgeProcessingSpan{}))
		require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Updates(map[string]any{
			"parse_status": types.ParseStatusFinalizing, "pending_subtasks_count": 1,
		}).Error)
		s := &ChunkExtractService{knowledgeRepo: f.repo, chunkRepo: f.chunkRepo}
		require.NoError(t, s.Handle(f.ctx, extractOrphanTask(t, "doc")))
		row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
		require.NoError(t, err)
		require.Zero(t, row.PendingSubtasksCount)
		require.Equal(t, types.ParseStatusCompleted, row.ParseStatus)
	})
	t.Run("chunk replaced", func(t *testing.T) {
		chunks := &extractOrphanChunkRepo{err: fmt.Errorf("get: %w", repository.ErrChunkNotFound)}
		s := &ChunkExtractService{chunkRepo: chunks}
		require.NoError(t, s.Handle(context.Background(), extractOrphanTask(t, "")))
	})
	t.Run("other chunk errors still retry", func(t *testing.T) {
		boom := errors.New("db down")
		s := &ChunkExtractService{chunkRepo: &extractOrphanChunkRepo{err: boom}}
		require.ErrorIs(t, s.Handle(context.Background(), extractOrphanTask(t, "")), boom)
	})
}

func TestChunkExtractLegacyParentAndChunkRecheck(t *testing.T) {
	boom := errors.New("database unavailable")
	for _, tc := range []struct {
		name                        string
		parentErr, recheckErr, want error
		reads                       int
	}{
		{"legacy parent gone", repository.ErrKnowledgeNotFound, nil, nil, 1},
		{"legacy parent read failed", boom, nil, boom, 1},
		{"chunk removed during extraction", nil, fmt.Errorf("recheck: %w", repository.ErrChunkNotFound), nil, 2},
		{"chunk recheck failed", nil, boom, boom, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chunks := &extractOrphanChunkRepo{
				first: &types.Chunk{ID: "c1", KnowledgeBaseID: "kb", Content: "text"},
				err:   tc.recheckErr,
			}
			repo := &extractOrphanKnowledgeRepo{err: tc.parentErr}
			if tc.parentErr != nil {
				chunks.first.KnowledgeID = "k1"
			}
			s := &ChunkExtractService{
				knowledgeRepo: repo, chunkRepo: chunks,
				template: &types.PromptTemplateStructured{Description: "extract"},
				modelService: &stubModelService{chatModel: graphReplyChat{
					resp: &types.ChatResponse{Content: `{"node":[],"relation":[]}`, FinishReason: "stop"},
				}},
				knowledgeBaseRepo: graphKBRepo{kb: &types.KnowledgeBase{
					ID: "kb", ExtractConfig: &types.ExtractConfig{Enabled: true},
				}},
			}
			require.ErrorIs(t, s.Handle(context.Background(), extractOrphanTask(t, "")), tc.want)
			require.Equal(t, tc.reads, chunks.reads)
			require.Zero(t, repo.finalized)
		})
	}
}
