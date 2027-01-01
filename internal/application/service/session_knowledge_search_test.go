package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type searchTenantService struct {
	interfaces.TenantService
	rc *types.RetrievalConfig
}

func (s *searchTenantService) GetTenantByID(context.Context, uint64) (*types.Tenant, error) {
	return &types.Tenant{ID: 1, RetrievalConfig: s.rc}, nil
}

type searchKBService struct {
	interfaces.KnowledgeBaseService
}

func (s *searchKBService) GetKnowledgeBasesByIDsOnly(_ context.Context, ids []string) ([]*types.KnowledgeBase, error) {
	kbs := make([]*types.KnowledgeBase, len(ids))
	for i, id := range ids {
		kbs[i] = &types.KnowledgeBase{ID: id, TenantID: 1}
	}
	return kbs, nil
}

// fakeRetrieval stands in for CHUNK_SEARCH and CHUNK_MERGE: it records the
// pipeline request it saw and serves canned retrieval results.
type fakeRetrieval struct {
	results []*types.SearchResult
	seen    types.PipelineRequest
}

func (f *fakeRetrieval) ActivationEvents() []types.EventType {
	return []types.EventType{types.CHUNK_SEARCH, types.CHUNK_MERGE}
}

func (f *fakeRetrieval) OnEvent(
	_ context.Context, event types.EventType, cm *types.ChatManage, next func() *chatpipeline.PluginError,
) *chatpipeline.PluginError {
	switch event {
	case types.CHUNK_SEARCH:
		f.seen = cm.PipelineRequest
		if len(f.results) == 0 {
			return chatpipeline.ErrSearchNothing
		}
		cm.SearchResult = f.results
	case types.CHUNK_MERGE:
		cm.MergeResult = cm.RerankResult
		if len(cm.MergeResult) == 0 {
			cm.MergeResult = cm.SearchResult
		}
	}
	return next()
}

func newSearchKnowledgeService(
	t *testing.T, rc *types.RetrievalConfig, models *rerankModelService, retrieval *fakeRetrieval,
) *sessionService {
	t.Helper()
	events := chatpipeline.NewEventManager()
	events.Register(retrieval)
	chatpipeline.NewPluginRerank(events, models, nil)
	chatpipeline.NewPluginFilterTopK(events)
	return &sessionService{
		cfg:                  &config.Config{Conversation: &config.ConversationConfig{}},
		tenantService:        &searchTenantService{rc: rc},
		knowledgeBaseService: &searchKBService{},
		modelService:         models,
		eventManager:         events,
	}
}

func searchKnowledgeCtx() context.Context {
	return types.WithCaller(context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1)),
		types.Caller{TenantID: 1, UserID: "u-1"})
}

func threeHits() []*types.SearchResult {
	return []*types.SearchResult{
		{ID: "c1", Content: "first", Score: 0.9, KnowledgeID: "k1"},
		{ID: "c2", Content: "second", Score: 0.8, KnowledgeID: "k2"},
		{ID: "c3", Content: "third", Score: 0.7, KnowledgeID: "k3"},
	}
}

func TestSearchKnowledge_defaultRerankReportsTenantModel(t *testing.T) {
	models := newRerankModelService()
	models.reranker = &scoredReranker{scores: []float64{0.1, 0.9, 0.6}}
	retrieval := &fakeRetrieval{results: threeHits()}
	svc := newSearchKnowledgeService(t, &types.RetrievalConfig{RerankModelID: "rr-1", RerankThreshold: 0.3},
		models, retrieval)

	got, err := svc.SearchKnowledge(searchKnowledgeCtx(), []string{"kb-1"}, nil, nil, "q", nil)
	require.NoError(t, err)

	require.Len(t, got.Results, 2)
	assert.Equal(t, "c2", got.Results[0].ID)
	d := got.Meta.Rerank
	require.NotNil(t, d)
	assert.Equal(t, types.RerankOutcomeOK, d.Outcome)
	assert.Equal(t, "rr-1", d.ModelID)
	assert.Equal(t, types.RerankModelSourceTenant, d.ModelSource)
	assert.Equal(t, 3, d.CandidateCount)
	assert.Equal(t, 2, d.ResultCount)
}

func TestSearchKnowledge_overridesReachThePipeline(t *testing.T) {
	models := newRerankModelService()
	retrieval := &fakeRetrieval{results: threeHits()}
	svc := newSearchKnowledgeService(t, nil, models, retrieval)
	vector := 0.42
	disabled := false

	got, err := svc.SearchKnowledge(searchKnowledgeCtx(), []string{"kb-1"}, nil, nil, "q",
		&types.KnowledgeSearchOptions{
			VectorThreshold: &vector, MatchCount: 2, DisableKeywordsMatch: true,
			Rerank: &types.RerankOptions{Enabled: &disabled},
		})
	require.NoError(t, err)

	assert.Equal(t, 0.42, retrieval.seen.VectorThreshold)
	assert.True(t, retrieval.seen.DisableKeywordsMatch)
	assert.Empty(t, retrieval.seen.RerankModelID, "a disabled rerank must not reach the pipeline")
	require.Len(t, got.Results, 2, "match_count cuts the final results")
	assert.Equal(t, types.RerankOutcomeDisabled, got.Meta.Rerank.Outcome)
}

func TestSearchKnowledge_explainsEmptyResults(t *testing.T) {
	models := newRerankModelService()
	models.reranker = &scoredReranker{scores: []float64{0.01, 0.02, 0.03}}
	svc := newSearchKnowledgeService(t, nil, models, &fakeRetrieval{results: threeHits()})

	got, err := svc.SearchKnowledge(searchKnowledgeCtx(), []string{"kb-1"}, nil, nil, "q",
		&types.KnowledgeSearchOptions{Rerank: &types.RerankOptions{ModelID: "rr-1"}})
	require.NoError(t, err)
	assert.Empty(t, got.Results)
	assert.Equal(t, types.RerankOutcomeAllBelowThreshold, got.Meta.Rerank.Outcome)
	assert.Equal(t, types.RerankModelSourceRequest, got.Meta.Rerank.ModelSource)
	assert.InDelta(t, 0.03, got.Meta.Rerank.TopScore, 1e-9)

	svc = newSearchKnowledgeService(t, nil, models, &fakeRetrieval{})
	got, err = svc.SearchKnowledge(searchKnowledgeCtx(), []string{"kb-1"}, nil, nil, "q", nil)
	require.NoError(t, err)
	assert.Empty(t, got.Results)
	assert.Equal(t, types.RerankOutcomeNoCandidates, got.Meta.Rerank.Outcome)
}

func TestSearchKnowledge_unavailableModelDegradesToRetrievalOrder(t *testing.T) {
	models := newRerankModelService()
	models.loadErr = errors.New("bad credentials")
	svc := newSearchKnowledgeService(t, &types.RetrievalConfig{RerankModelID: "rr-1"}, models,
		&fakeRetrieval{results: threeHits()})

	got, err := svc.SearchKnowledge(searchKnowledgeCtx(), []string{"kb-1"}, nil, nil, "q", nil)
	require.NoError(t, err)
	require.Len(t, got.Results, 3)
	assert.Equal(t, "c1", got.Results[0].ID)
	d := got.Meta.Rerank
	assert.Equal(t, types.RerankOutcomeModelUnavailable, d.Outcome)
	assert.Equal(t, "bad credentials", d.Error)
	assert.Equal(t, types.RerankModelSourceTenant, d.ModelSource)
}

func TestSearchKnowledge_rejectsUnknownRequestedModel(t *testing.T) {
	svc := newSearchKnowledgeService(t, nil, newRerankModelService(), &fakeRetrieval{results: threeHits()})
	_, err := svc.SearchKnowledge(searchKnowledgeCtx(), []string{"kb-1"}, nil, nil, "q",
		&types.KnowledgeSearchOptions{Rerank: &types.RerankOptions{ModelID: "missing"}})
	require.Error(t, err)
}

func TestSearchKnowledgeRerankThresholdByKnowledgeBase(t *testing.T) {
	var configured types.KnowledgeBase
	const raw = `{"id":"kb","tenant_id":1,"retrieval_config":{"rerank_threshold":0.08}}`
	require.NoError(t, json.Unmarshal([]byte(raw), &configured))
	var zeroKB types.KnowledgeBase
	const rawZero = `{"id":"zero","tenant_id":1,"retrieval_config":{"rerank_threshold":0}}`
	require.NoError(t, json.Unmarshal([]byte(rawZero), &zeroKB))
	shared := configured
	shared.ID, shared.TenantID = "shared", 2
	zero := 0.0
	request := 0.2
	for _, tc := range []struct {
		name    string
		ids     []string
		request *float64
		want    float64
		hits    int
	}{
		{"single KB", []string{"kb"}, nil, 0.08, 1},
		{"explicit request wins", []string{"kb"}, &request, 0.2, 0},
		{"explicit zero wins", []string{"kb"}, &zero, 0, 3},
		{"zero KB threshold", []string{"zero"}, nil, 0, 3},
		{"unset inherits", []string{"plain"}, nil, 0.25, 0},
		{"shared KB", []string{"shared"}, nil, 0.25, 0},
		{"multiple KBs", []string{"kb", "plain"}, nil, 0.25, 0},
		{"one target after filtering", []string{"kb", "denied"}, nil, 0.25, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			models := newRerankModelService()
			models.reranker = &scoredReranker{scores: []float64{0.09, 0.04, 0.01}}
			tenant := &types.RetrievalConfig{RerankModelID: "rr-1", RerankThreshold: 0.25}
			svc := newSearchKnowledgeService(t, tenant, models, &fakeRetrieval{results: threeHits()})
			svc.knowledgeBaseService = &suggestionKBService{kbs: map[string]*types.KnowledgeBase{
				"kb":     &configured,
				"plain":  {ID: "plain", TenantID: 1},
				"zero":   &zeroKB,
				"shared": &shared,
				"denied": {ID: "denied", TenantID: 2},
			}}
			svc.kbShareService = &suggestionKBShareService{allowed: map[string]bool{"shared": true}}
			var opts *types.KnowledgeSearchOptions
			if tc.request != nil {
				opts = &types.KnowledgeSearchOptions{Rerank: &types.RerankOptions{Threshold: tc.request}}
			}
			got, err := svc.SearchKnowledge(searchKnowledgeCtx(), tc.ids, nil, nil, "q", opts)
			require.NoError(t, err)
			require.NotNil(t, got.Meta.Rerank)
			assert.Equal(t, tc.want, got.Meta.Rerank.Threshold)
			assert.Len(t, got.Results, tc.hits)
			assert.Equal(t, 0.25, tenant.RerankThreshold)
		})
	}
}

func TestSearchKnowledgeScopesKeepTenantThreshold(t *testing.T) {
	svc := newTagTargetSessionService()
	threshold := 0.08
	kb := svc.knowledgeBaseService.(*tagTargetKnowledgeBaseService).kbs["doc-kb"]
	kb.RetrievalConfig = &types.KnowledgeBaseRetrievalConfig{RerankThreshold: &threshold}
	for _, tc := range []struct {
		name  string
		files []string
		tags  []types.TagScope
	}{
		{"files", []string{"doc-1"}, nil},
		{"tags", nil, []types.TagScope{{KnowledgeBaseID: kb.ID, TagIDs: []string{"tag-a"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			targets, defaults, err := svc.resolveSearchTargets(
				tagTargetContext(), kb.TenantID, []string{kb.ID}, tc.files, tc.tags,
			)
			require.NoError(t, err)
			require.Len(t, targets, 1)
			require.Nil(t, defaults)
		})
	}
}
