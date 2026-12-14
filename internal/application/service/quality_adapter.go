package service

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/service/quality"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/reranking"
	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// Share the exact retrieval interval with KnowledgeQA. Probes never enter
// executeQA or acquire/modify a live session, history, sandbox or memory.
func knowledgeRAGPlan(cm *types.ChatManage, isolated, effective, answer bool) []types.EventType {
	return types.NewPipelineBuilder().
		AddIf(!isolated && cm.MaxRounds > 0, types.LOAD_HISTORY).
		AddIf(!isolated, types.MEMORY_RECALL).
		AddIf(!effective, types.QUERY_UNDERSTAND).
		Add(types.CHUNK_SEARCH_PARALLEL, types.CHUNK_RERANK).
		AddIf(!isolated && cm.WebSearchEnabled, types.WEB_FETCH).
		Add(types.CHUNK_MERGE, types.FILTER_TOP_K).
		AddIf(!isolated && cm.DataAnalysisEnabled, types.DATA_ANALYSIS).
		AddIf(answer, types.INTO_CHAT_MESSAGE, types.CHAT_COMPLETION_STREAM).Build()
}

type qualityAdapter struct{ s *sessionService }

func NewQualityRunner(sessions interfaces.SessionService) (quality.Runner, error) {
	s, ok := sessions.(*sessionService)
	if !ok {
		return nil, errors.New("quality runner needs a session service")
	}
	return &qualityAdapter{s}, nil
}

func (a *qualityAdapter) Defaults(ctx context.Context, profile string, rc *types.RetrievalConfig) (quality.Policy, error) {
	s := a.s
	cfg := s.cfg.Conversation
	model, _, err := resolveRerankModelID(ctx, s.modelService, "", rc)
	if err != nil {
		return quality.Policy{}, err
	}
	v, k := rc.GetEffectiveRRFWeights()
	p := quality.Policy{Mode: retrieval.Hybrid, RerankEnabled: model != "", RetrievalConfig: types.RetrievalConfig{
		EmbeddingTopK: rc.GetEffectiveEmbeddingTopK(), VectorThreshold: rc.GetEffectiveVectorThreshold(),
		KeywordThreshold: rc.GetEffectiveKeywordThreshold(), RerankThreshold: rc.GetEffectiveRerankThreshold(),
		RerankTopK: rc.GetEffectiveRerankTopK(), RerankModelID: model, RRFK: rc.GetEffectiveRRFK(),
		RRFVectorWeight: v, RRFKeywordWeight: k,
	}}
	if profile == retrieval.Quick || profile == retrieval.AgentTool {
		p.EmbeddingTopK = cfg.EmbeddingTopK
		p.RerankTopK = cfg.RerankTopK
		p.VectorThreshold = cfg.VectorThreshold
		p.KeywordThreshold = cfg.KeywordThreshold
		p.RerankThreshold = cfg.RerankThreshold
		if profile == retrieval.AgentTool {
			p.Limit = 10
			p.RerankTopK = p.Limit
			if p.EmbeddingTopK <= 0 {
				p.EmbeddingTopK = 30
			}
			if p.VectorThreshold == 0 {
				p.VectorThreshold = .6
			}
			if p.KeywordThreshold == 0 {
				p.KeywordThreshold = .5
			}
			if p.RerankThreshold <= 0 {
				p.RerankThreshold = reranking.DefaultThreshold
			}
		}
	}
	return p, nil
}

func (a *qualityAdapter) Retrieve(ctx context.Context, p quality.Plan) ([]*types.SearchResult, error) {
	if !types.PrivateEvaluation(ctx) || len(p.Targets) != 1 {
		return nil, quality.ErrDenied
	}
	switch p.Profile {
	case retrieval.AgentTool:
		return a.tool(ctx, p)
	case retrieval.Quick, retrieval.SearchAPI:
		cm := probeChat(p)
		if p.Profile == retrieval.SearchAPI {
			return a.s.runKnowledgeSearchPipeline(ctx, cm, len(p.Targets))
		}
		return a.s.runRetrievalStages(ctx, cm, knowledgeRAGPlan(cm, true, true, false))
	default:
		return nil, quality.ErrInvalid
	}
}

func probeChat(p quality.Plan) *types.ChatManage {
	cfg := p.Effective
	return &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			Query: p.Query, TenantID: p.Targets[0].TenantID,
			KnowledgeBaseIDs: p.Targets.GetAllKnowledgeBaseIDs(), KnowledgeIDs: p.Targets[0].KnowledgeIDs,
			SearchTargets: p.Targets,
			EmbeddingTopK: cfg.EmbeddingTopK, VectorThreshold: cfg.VectorThreshold, KeywordThreshold: cfg.KeywordThreshold,
			RerankTopK: cfg.RerankTopK, RerankThreshold: cfg.RerankThreshold, RerankModelID: cfg.RerankModelID,
		},
		PipelineState: types.PipelineState{RewriteQuery: p.Query},
	}
}

func (a *qualityAdapter) tool(ctx context.Context, p quality.Plan) ([]*types.SearchResult, error) {
	var model rerank.Reranker
	var err error
	if p.Effective.RerankEnabled {
		model, err = a.s.modelService.GetRerankModel(ctx, p.Effective.RerankModelID)
		if err != nil {
			return nil, quality.ErrUnavailable
		}
	}
	var results []*types.SearchResult
	t := tools.NewSearchKnowledgeTool(a.s.knowledgeBaseService, a.s.knowledgeService, a.s.chunkService,
		p.Targets, model, a.s.cfg).WithProbe(p.Effective.RetrievalConfig, func(rows []*types.SearchResult) { results = rows })
	input, _ := json.Marshal(tools.SearchKnowledgeInput{
		Query: p.Query, Limit: p.Effective.Limit, Mode: p.Effective.Mode,
	})
	result, err := t.Execute(ctx, input)
	if err != nil || result == nil || !result.Success {
		return nil, quality.ErrUnavailable
	}
	return results, nil
}
