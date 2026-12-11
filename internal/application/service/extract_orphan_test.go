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
	err error
}

func (r *extractOrphanKnowledgeRepo) GetKnowledgeByIDOnly(context.Context, string) (*types.Knowledge, error) {
	return nil, r.err
}

func (r *extractOrphanKnowledgeRepo) FinalizeSubtask(context.Context, string, int) (int, bool, error) {
	return 0, false, nil
}

type extractOrphanChunkRepo struct {
	interfaces.ChunkRepository
	err error
}

func (r *extractOrphanChunkRepo) GetChunkByID(context.Context, uint64, string) (*types.Chunk, error) {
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
		s := &ChunkExtractService{
			knowledgeRepo: &extractOrphanKnowledgeRepo{err: fmt.Errorf("lookup: %w", repository.ErrKnowledgeNotFound)},
			chunkRepo:     &extractOrphanChunkRepo{err: repository.ErrChunkNotFound},
		}
		require.NoError(t, s.Handle(context.Background(), extractOrphanTask(t, "k1")))
	})
	t.Run("chunk replaced", func(t *testing.T) {
		s := &ChunkExtractService{chunkRepo: &extractOrphanChunkRepo{err: fmt.Errorf("get: %w", repository.ErrChunkNotFound)}}
		require.NoError(t, s.Handle(context.Background(), extractOrphanTask(t, "")))
	})
	t.Run("other chunk errors still retry", func(t *testing.T) {
		boom := errors.New("db down")
		s := &ChunkExtractService{chunkRepo: &extractOrphanChunkRepo{err: boom}}
		require.ErrorIs(t, s.Handle(context.Background(), extractOrphanTask(t, "")), boom)
	})
}
