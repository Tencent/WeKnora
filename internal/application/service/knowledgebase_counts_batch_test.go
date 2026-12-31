package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type batchCountKBRepository struct {
	interfaces.KnowledgeBaseRepository
	calls    int
	tenantID uint64
	ids      []string
	faqIDs   []string
	countErr error
	empty    bool
}

func (r *batchCountKBRepository) ListKnowledgeBasesByTenantID(context.Context, uint64) ([]*types.KnowledgeBase, error) {
	if r.empty {
		return nil, nil
	}
	return []*types.KnowledgeBase{
		{ID: "doc", TenantID: 7, Type: types.KnowledgeBaseTypeDocument},
		{ID: "faq", TenantID: 7, Type: types.KnowledgeBaseTypeFAQ},
	}, nil
}

// No per-row repositories are installed: list enrichment must use grouped counts.
func (r *batchCountKBRepository) GetKnowledgeBaseCounts(
	ctx context.Context, tenantID uint64, ids, faqIDs []string,
) (map[string]types.KnowledgeBaseCounts, error) {
	r.calls++
	r.tenantID = tenantID
	r.ids = ids
	r.faqIDs = faqIDs
	if r.countErr != nil {
		return nil, r.countErr
	}
	return map[string]types.KnowledgeBaseCounts{
		"doc": {KnowledgeCount: 3, ProcessingCount: 2}, "faq": {ChunkCount: 5},
	}, nil
}
func TestKnowledgeBaseListsBatchCounts(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(map[bool]string{false: "context tenant", true: "explicit tenant"}[explicit], func(t *testing.T) {
			repo := &batchCountKBRepository{}
			service := &knowledgeBaseService{repo: repo}
			ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(99))
			var kbs []*types.KnowledgeBase
			var err error
			if explicit {
				kbs, err = service.ListKnowledgeBasesByTenantID(ctx, 7)
			} else {
				ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(7))
				kbs, err = service.ListKnowledgeBases(ctx)
			}
			require.NoError(t, err)
			require.Equal(t, 1, repo.calls)
			require.Equal(t, uint64(7), repo.tenantID)
			require.ElementsMatch(t, []string{"doc", "faq"}, repo.ids)
			require.Equal(t, []string{"faq"}, repo.faqIDs)
			require.EqualValues(t, 3, kbs[0].KnowledgeCount)
			require.EqualValues(t, 2, kbs[0].ProcessingCount)
			require.True(t, kbs[0].IsProcessing)
			require.EqualValues(t, 5, kbs[1].ChunkCount)
			require.False(t, kbs[1].IsProcessing)
		})
	}
}

func TestKnowledgeBaseListCountFailurePreservesList(t *testing.T) {
	repo := &batchCountKBRepository{countErr: errors.New("counts unavailable")}
	service := &knowledgeBaseService{repo: repo}
	kbs, err := service.ListKnowledgeBasesByTenantID(t.Context(), 7)
	require.NoError(t, err)
	require.Len(t, kbs, 2)
	require.Zero(t, kbs[0].KnowledgeCount)
}

func TestKnowledgeBaseListEmptySkipsCounts(t *testing.T) {
	repo := &batchCountKBRepository{empty: true}
	service := &knowledgeBaseService{repo: repo}
	kbs, err := service.ListKnowledgeBasesByTenantID(t.Context(), 7)
	require.NoError(t, err)
	require.Empty(t, kbs)
	require.Zero(t, repo.calls)
}
