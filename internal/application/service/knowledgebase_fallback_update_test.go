package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestUpdateKnowledgeBaseSummaryFallbackPreservesAndClears(t *testing.T) {
	repo := &storageUpdateKBRepo{kb: types.KnowledgeBase{ID: "kb-1", TenantID: 1, SummaryFallbackModelIDs: []string{"chat-1"}}}
	svc := newVLMUpdateService(newFakeKBRepo())
	svc.repo = repo
	ctx := context.Background()
	_, err := svc.UpdateKnowledgeBase(ctx, "kb-1", "name", "", &types.KnowledgeBaseConfig{}, nil)
	require.NoError(t, err)
	require.Equal(t, []string{"chat-1"}, repo.kb.SummaryFallbackModelIDs)
	empty := []string{}
	_, err = svc.UpdateKnowledgeBase(ctx, "kb-1", "name", "", &types.KnowledgeBaseConfig{SummaryFallbackModelIDs: &empty}, nil)
	require.NoError(t, err)
	require.Empty(t, repo.kb.SummaryFallbackModelIDs)
	ids := []string{"chat-1"}
	_, err = svc.UpdateKnowledgeBase(ctx, "kb-1", "name", "", &types.KnowledgeBaseConfig{SummaryFallbackModelIDs: &ids}, nil)
	require.NoError(t, err)
	require.Equal(t, ids, repo.kb.SummaryFallbackModelIDs)
}
