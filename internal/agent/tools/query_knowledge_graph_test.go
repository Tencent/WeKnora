package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubKnowledgeBaseService struct {
	kb            *types.KnowledgeBase
	results       []*types.SearchResult
	err           error
	getKBPanicIDs map[string]bool
}

func (s *stubKnowledgeBaseService) CreateKnowledgeBase(context.Context, *types.KnowledgeBase) (*types.KnowledgeBase, error) {
	return nil, nil
}

func (s *stubKnowledgeBaseService) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return s.kb, nil
}

func (s *stubKnowledgeBaseService) GetKnowledgeBaseByIDOnly(
	_ context.Context, id string,
) (*types.KnowledgeBase, error) {
	if s.getKBPanicIDs[id] {
		panic("test: knowledge base lookup panicked")
	}
	if s.kb == nil {
		return nil, nil
	}
	// Mirror GetKnowledgeBaseByIDOnly's normalization of legacy graph configs
	// on a separate value for each concurrent lookup.
	kb := *s.kb
	kb.EnsureDefaults()
	return &kb, nil
}

func (s *stubKnowledgeBaseService) GetKnowledgeBasesByIDsOnly(context.Context, []string) ([]*types.KnowledgeBase, error) {
	return nil, nil
}

func (s *stubKnowledgeBaseService) FillKnowledgeBaseCounts(context.Context, *types.KnowledgeBase) error {
	return nil
}

func (s *stubKnowledgeBaseService) ListKnowledgeBases(context.Context) ([]*types.KnowledgeBase, error) {
	return nil, nil
}

func (s *stubKnowledgeBaseService) ListKnowledgeBasesByTenantID(context.Context, uint64) ([]*types.KnowledgeBase, error) {
	return nil, nil
}

func (s *stubKnowledgeBaseService) UpdateKnowledgeBase(
	context.Context,
	string,
	string,
	string,
	*types.KnowledgeBaseConfig,
	*types.VLMConfig,
) (*types.KnowledgeBase, error) {
	return nil, nil
}

func (s *stubKnowledgeBaseService) DeleteKnowledgeBase(context.Context, string) error {
	return nil
}

func (s *stubKnowledgeBaseService) TogglePinKnowledgeBase(context.Context, string) (*types.KnowledgeBase, error) {
	return nil, nil
}

func (s *stubKnowledgeBaseService) HybridSearch(context.Context, string, types.SearchParams) ([]*types.SearchResult, error) {
	return s.results, s.err
}

func (s *stubKnowledgeBaseService) HybridSearchWithRerank(
	ctx context.Context, id string, params types.SearchParams,
) (*types.RetrievalResult, error) {
	results, err := s.HybridSearch(ctx, id, params)
	return &types.RetrievalResult{Results: results}, err
}

func (s *stubKnowledgeBaseService) ReadChunkImage(context.Context, *types.SearchResult) ([]byte, error) {
	return nil, nil
}

func (s *stubKnowledgeBaseService) GetQueryEmbedding(context.Context, string, string) ([]float32, error) {
	return nil, nil
}

func (s *stubKnowledgeBaseService) ResolveEmbeddingModelKeys(context.Context, []*types.KnowledgeBase) map[string]string {
	return nil
}

func (s *stubKnowledgeBaseService) CopyKnowledgeBase(
	context.Context,
	string,
	string,
) (*types.KnowledgeBase, *types.KnowledgeBase, error) {
	return nil, nil, nil
}

func (s *stubKnowledgeBaseService) DuplicateKnowledgeBase(
	context.Context,
	string,
) (*types.KnowledgeBase, error) {
	return nil, nil
}

func (s *stubKnowledgeBaseService) GetRepository() interfaces.KnowledgeBaseRepository {
	return nil
}

func (s *stubKnowledgeBaseService) ProcessKBDelete(context.Context, *asynq.Task) error {
	return nil
}

func TestQueryKnowledgeGraph_ReportsConfiguredEntityAndRelationTypes(t *testing.T) {
	tool := NewQueryKnowledgeGraphTool(&stubKnowledgeBaseService{
		kb: &types.KnowledgeBase{
			ID: "kb-1",
			ExtractConfig: &types.ExtractConfig{
				Enabled: true,
				Nodes: []*types.GraphNode{
					{Name: "合同"},
					{Name: "法务部门"},
					{Name: "审批流程"},
					{Name: "合同"},
					nil,
					{Name: ""},
				},
				Relations: []*types.GraphRelation{
					{Type: "属于"},
					{Type: "管理"},
					{Type: "审批"},
					{Type: "管理"},
					{Type: ""},
					nil,
				},
			},
		},
		results: []*types.SearchResult{
			{
				ID:             "chunk-approval-1",
				Content:        "合同审批流程由法务部门与采购部门共同维护，法务部门负责合规审查。",
				KnowledgeID:    "doc-approval",
				KnowledgeTitle: "合同审批管理制度",
				Score:          0.97,
				MatchType:      types.MatchTypeEmbedding,
			},
			{
				ID:             "chunk-approval-2",
				Content:        "采购申请提交后进入合同审批流程，审批完成后归档到合同台账。",
				KnowledgeID:    "doc-procurement",
				KnowledgeTitle: "采购与合同协作规范",
				Score:          0.89,
				MatchType:      types.MatchTypeKeywords,
			},
			{
				ID:             "chunk-approval-3",
				Content:        "法务部门管理标准合同模板，并维护合同风险审查清单。",
				KnowledgeID:    "doc-legal",
				KnowledgeTitle: "法务部职责说明",
				Score:          0.84,
				MatchType:      types.MatchTypeEmbedding,
			},
		},
	})

	args, err := json.Marshal(QueryKnowledgeGraphInput{
		KnowledgeBaseIDs: []string{"kb-1"},
		Query:            "合同审批与法务协作",
	})
	require.NoError(t, err)

	result, err := tool.Execute(context.Background(), args)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.True(t, result.Success)
	t.Logf("tool output:\n%s", result.Output)

	assert.Contains(t, result.Output, "Entity Types (3)")
	assert.Contains(t, result.Output, "Relationship Types (3)")
	assert.NotContains(t, result.Output, "No entity types configured")
	assert.NotContains(t, result.Output, "No relationship types configured")
	assert.Contains(t, result.Output, "合同")
	assert.Contains(t, result.Output, "法务部门")
	assert.Contains(t, result.Output, "审批流程")
	assert.Contains(t, result.Output, "管理")
	assert.Contains(t, result.Output, "审批")
	assert.Contains(t, result.Output, "✓ Found 0 relations and 3 relevant chunks (deduplicated)")
	assert.Contains(t, result.Output, "Result #1:")
	assert.Contains(t, result.Output, "Result #2:")
	assert.Contains(t, result.Output, "Result #3:")
	assert.Contains(t, result.Output, "合同审批管理制度")

	graphConfig, ok := result.Data["graph_config"].(map[string]interface{})
	require.True(t, ok)
	assert.ElementsMatch(t, []string{"合同", "审批流程", "法务部门"}, graphConfig["nodes"])
	assert.ElementsMatch(t, []string{"属于", "审批", "管理"}, graphConfig["relations"])
}

func TestQueryKnowledgeGraph_MissingKnowledgeBaseDoesNotPanic(t *testing.T) {
	tool := NewQueryKnowledgeGraphTool(&stubKnowledgeBaseService{})

	args, err := json.Marshal(QueryKnowledgeGraphInput{
		KnowledgeBaseIDs: []string{"kb-deleted"},
		Query:            "Acme",
	})
	require.NoError(t, err)

	result, err := tool.Execute(context.Background(), args)
	require.NoError(t, err)
	require.True(t, result.Success)
	require.Contains(t, result.Output, "knowledge base kb-deleted not found")
	errs, ok := result.Data["errors"].([]string)
	require.True(t, ok)
	require.Len(t, errs, 1)
	require.Contains(t, errs[0], "knowledge base kb-deleted not found")
}

func TestQueryKnowledgeGraph_WorkerPanicIsContained(t *testing.T) {
	// The failing KB and a healthy KB are queried together: a panic in one
	// worker must not prevent the other KB from contributing results.
	tool := NewQueryKnowledgeGraphTool(&stubKnowledgeBaseService{
		kb: &types.KnowledgeBase{ID: "kb-healthy", ExtractConfig: &types.ExtractConfig{
			Enabled: true, Nodes: []*types.GraphNode{{Name: "Acme"}},
		}},
		getKBPanicIDs: map[string]bool{"kb-panics": true},
		results: []*types.SearchResult{{
			ID: "healthy-hit", KnowledgeID: "doc-healthy",
			Content: "healthy result", Score: 0.9,
		}},
	})

	args, err := json.Marshal(QueryKnowledgeGraphInput{
		KnowledgeBaseIDs: []string{"kb-panics", "kb-healthy"},
		Query:            "Acme",
	})
	require.NoError(t, err)

	result, err := tool.Execute(context.Background(), args)
	require.NoError(t, err)
	require.True(t, result.Success)
	require.Contains(t, result.Output, errGraphQueryPanicked.Error())
	require.Contains(t, result.Output, "healthy result")
	errs, ok := result.Data["errors"].([]string)
	require.True(t, ok)
	require.Len(t, errs, 1)
	require.Contains(t, errs[0], errGraphQueryPanicked.Error())
}

// documentIndexService answers HybridSearch the way an index does: with a
// document filter it returns that document's chunks, without one the top
// hits of the knowledge base, which all belong to another document here.
type documentIndexService struct {
	stubKnowledgeBaseService
	searches []types.SearchParams
}

func (s *documentIndexService) HybridSearch(
	_ context.Context, _ string, params types.SearchParams,
) ([]*types.SearchResult, error) {
	s.searches = append(s.searches, params)
	if slices.Contains(params.KnowledgeIDs, "doc-a") {
		return []*types.SearchResult{{
			ID: "c-a", KnowledgeID: "doc-a", KnowledgeBaseID: "kb-1", Content: "Docker in doc-a", Score: 0.4,
		}}, nil
	}
	var hits []*types.SearchResult
	for i := range params.MatchCount {
		hits = append(hits, &types.SearchResult{
			ID: fmt.Sprintf("c-b%d", i), KnowledgeID: "doc-b", KnowledgeBaseID: "kb-1",
			Content: "Docker in doc-b", Score: 0.9,
		})
	}
	return hits, nil
}

// A scope narrowed to one document must reach the index. Filtering the
// knowledge base's top hits afterwards left nothing whenever other documents
// ranked higher, so the tool reported no text for a document that has it.
func TestQueryKnowledgeGraph_TextSearchRunsInsideDocumentScope(t *testing.T) {
	kb := &types.KnowledgeBase{ID: "kb-1", ExtractConfig: &types.ExtractConfig{
		Enabled: true, Nodes: []*types.GraphNode{{Name: "技术"}},
	}}
	args, err := json.Marshal(QueryKnowledgeGraphInput{KnowledgeBaseIDs: []string{"kb-1"}, Query: "Docker"})
	require.NoError(t, err)

	index := &documentIndexService{stubKnowledgeBaseService: stubKnowledgeBaseService{kb: kb}}
	tool := NewQueryKnowledgeGraphTool(index, types.SearchTargets{{
		Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "kb-1", KnowledgeIDs: []string{"doc-a"},
	}})
	result, err := tool.Execute(context.Background(), args)
	require.NoError(t, err)
	rows, ok := result.Data["results"].([]map[string]interface{})
	require.True(t, ok, "expected text rows, got: %s", result.Output)
	require.Len(t, rows, 1)
	assert.Equal(t, "c-a", rows[0]["chunk_id"])

	// A whole knowledge base in scope is still one unfiltered search.
	index = &documentIndexService{stubKnowledgeBaseService: stubKnowledgeBaseService{kb: kb}}
	tool = NewQueryKnowledgeGraphTool(index, types.SearchTargets{{
		Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1",
	}})
	_, err = tool.Execute(context.Background(), args)
	require.NoError(t, err)
	require.Len(t, index.searches, 1)
	assert.Empty(t, index.searches[0].KnowledgeIDs)

	// Two targets in one knowledge base are searched separately and merged
	// into one top-N by score.
	index = &documentIndexService{stubKnowledgeBaseService: stubKnowledgeBaseService{kb: kb}}
	tool = NewQueryKnowledgeGraphTool(index, types.SearchTargets{
		{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "kb-1", KnowledgeIDs: []string{"doc-a"}},
		{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "kb-1", KnowledgeIDs: []string{"doc-b"}},
	})
	result, err = tool.Execute(context.Background(), args)
	require.NoError(t, err)
	require.Len(t, index.searches, 2)
	assert.Len(t, result.Data["results"], 10)
}
