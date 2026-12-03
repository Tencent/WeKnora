package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestProcessChunksBudgetRefusesBeforeAnyModelOrDeletion(t *testing.T) {
	knowledge := &types.Knowledge{
		ID: "budget-doc", TenantID: 1, KnowledgeBaseID: "kb",
		Title: strings.Repeat("Title", 100), ParseStatus: types.ParseStatusProcessing,
	}
	repo := &embedFailureKnowledgeRepo{knowledge: knowledge}
	chunks := &deleteCountingChunkRepo{}
	// A model lookup, index operation or chunk deletion is a test failure:
	// all optional services stay nil and the original chunk row stays intact.
	svc := &knowledgeService{repo: repo, chunkRepo: chunks}
	kb := &types.KnowledgeBase{
		ID: "kb", TenantID: 1, EmbeddingModelID: "model",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true},
		ChunkingConfig:   types.ChunkingConfig{TokenLimit: 10},
	}
	row := types.ParsedChunk{Content: "ID=00123 Date=2026-12-03 Rate=12.50%", ContextHeader: "Sheet1 row 2"}
	err := svc.processChunks(context.Background(), kb, knowledge, []types.ParsedChunk{row})
	require.ErrorIs(t, err, asynq.SkipRetry)
	require.Zero(t, chunks.deletes)
	require.Len(t, repo.updates, 1)
	require.Equal(t, types.ParseStatusFailed, repo.updates[0].ParseStatus)
	require.Contains(t, repo.updates[0].ErrorMessage, "source and required context retained")
}

func TestProcessChunksBudgetDoesNotOverwriteConcurrentCancellation(t *testing.T) {
	knowledge := &types.Knowledge{
		ID: "budget-doc", TenantID: 1, KnowledgeBaseID: "kb",
		Title: strings.Repeat("Title", 100), ParseStatus: types.ParseStatusProcessing,
	}
	cancelled := *knowledge
	cancelled.ParseStatus = types.ParseStatusCancelled
	repo := &embedFailureKnowledgeRepo{knowledge: knowledge, stored: &cancelled, storedAfterReads: 1}
	chunks := &deleteCountingChunkRepo{}
	svc := &knowledgeService{repo: repo, chunkRepo: chunks}
	kb := &types.KnowledgeBase{
		ID: "kb", TenantID: 1, EmbeddingModelID: "model",
		IndexingStrategy: types.IndexingStrategy{
			VectorEnabled: true,
		}, ChunkingConfig: types.ChunkingConfig{TokenLimit: 10},
	}
	_ = svc.processChunks(context.Background(), kb, knowledge, []types.ParsedChunk{{Content: "00123 12.50%"}})
	require.Empty(t, repo.updates)
	require.Zero(t, chunks.deletes)
}

type budgetStateWriteFailureRepo struct {
	*embedFailureKnowledgeRepo
	cause error
}

func (r budgetStateWriteFailureRepo) UpdateKnowledge(context.Context, *types.Knowledge) error {
	return r.cause
}

func TestProcessChunksBudgetStateWriteFailureRemainsRetryable(t *testing.T) {
	knowledge := &types.Knowledge{
		ID: "budget-doc", TenantID: 1, KnowledgeBaseID: "kb",
		Title: strings.Repeat("Title", 100), ParseStatus: types.ParseStatusProcessing,
	}
	cause := errors.New("controlled state write failure")
	repo := budgetStateWriteFailureRepo{
		embedFailureKnowledgeRepo: &embedFailureKnowledgeRepo{knowledge: knowledge},
		cause:                     cause,
	}
	svc := &knowledgeService{repo: repo, chunkRepo: &deleteCountingChunkRepo{}}
	kb := &types.KnowledgeBase{
		ID: "kb", TenantID: 1, EmbeddingModelID: "model",
		IndexingStrategy: types.IndexingStrategy{
			VectorEnabled: true,
		}, ChunkingConfig: types.ChunkingConfig{TokenLimit: 10},
	}
	err := svc.processChunks(context.Background(), kb, knowledge, []types.ParsedChunk{{Content: "00123 12.50%"}})
	require.ErrorIs(t, err, cause)
	require.NotErrorIs(t, err, asynq.SkipRetry, "an unrecorded refusal must not be acknowledged")
}
