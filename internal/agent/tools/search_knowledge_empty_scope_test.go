package tools

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
)

type countingSearchKBService struct {
	interfaces.KnowledgeBaseService
	calls atomic.Int32
}

func (s *countingSearchKBService) HybridSearch(
	_ context.Context, _ string, _ types.SearchParams,
) ([]*types.SearchResult, error) {
	s.calls.Add(1)
	return nil, nil
}

func TestSearchKnowledgeSkipsEmptyDocScopeTarget(t *testing.T) {
	kbSvc := &countingSearchKBService{}
	tool := &SearchKnowledgeTool{
		knowledgeBaseService: kbSvc,
	}

	targets := types.SearchTargets{
		{
			Type:            types.SearchTargetTypeKnowledge,
			KnowledgeBaseID: "kb-1",
			ScopeTagIDs:     []string{"tag-empty"},
		},
	}
	kbModes := map[string]kbSearchMode{
		"kb-1": {mode: SearchModeHybrid},
	}
	kbList := []*types.KnowledgeBase{
		{ID: "kb-1", Type: types.KnowledgeBaseTypeDocument},
	}

	results, failures, calls, _ := tool.concurrentSearchByTargets(
		context.Background(),
		"refund policy",
		SearchModeHybrid,
		kbModes,
		targets,
		kbList,
		10,
		0.5,
		0.5,
		map[string]string{"kb-1": types.KnowledgeBaseTypeDocument},
	)

	assert.Empty(t, results)
	assert.Empty(t, failures)
	assert.Zero(t, calls)
	assert.Zero(t, kbSvc.calls.Load())
}
