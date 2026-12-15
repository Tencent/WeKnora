package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/service/quality"
	"github.com/Tencent/WeKnora/internal/event"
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

// NewQualityRunner connects probes to production retrieval and answer generation.
func NewQualityRunner(sessions interfaces.SessionService) (quality.Runner, error) {
	s, ok := sessions.(*sessionService)
	if !ok {
		return nil, errors.New("quality runner needs a session service")
	}
	return &qualityAdapter{s}, nil
}

func (a *qualityAdapter) Defaults(
	ctx context.Context,
	profile string,
	rc *types.RetrievalConfig,
) (quality.Policy, error) {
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
			Query:            p.Query,
			TenantID:         p.Targets[0].TenantID,
			KnowledgeBaseIDs: p.Targets.GetAllKnowledgeBaseIDs(),
			KnowledgeIDs:     p.Targets[0].KnowledgeIDs,
			SearchTargets:    p.Targets,
			EmbeddingTopK:    cfg.EmbeddingTopK,
			VectorThreshold:  cfg.VectorThreshold,
			KeywordThreshold: cfg.KeywordThreshold,
			RerankTopK:       cfg.RerankTopK,
			RerankThreshold:  cfg.RerankThreshold,
			RerankModelID:    cfg.RerankModelID,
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
	t := tools.NewSearchKnowledgeTool(
		a.s.knowledgeBaseService,
		a.s.knowledgeService,
		a.s.chunkService,
		p.Targets,
		model,
		a.s.cfg,
	).WithProbe(p.Effective.RetrievalConfig, func(rows []*types.SearchResult) { results = rows })
	input, _ := json.Marshal(tools.SearchKnowledgeInput{
		Query: p.Query, Limit: p.Effective.Limit, Mode: p.Effective.Mode,
	})
	result, err := t.Execute(ctx, input)
	if err != nil || result == nil || !result.Success {
		return nil, quality.ErrUnavailable
	}
	// Never copy arbitrary backend errors, tool text or provider metadata into a report.
	if mode, ok := result.Data["mode"].(string); ok && p.Tool != nil && mode != p.Tool.Requested {
		switch mode {
		case retrieval.Semantic:
			p.Tool.Mode, p.Tool.Fallback = mode, "no_keyword_index"
		case retrieval.Keyword:
			p.Tool.Mode, p.Tool.Fallback = mode, "vector_unavailable"
		}
	}
	return results, nil
}

func (a *qualityAdapter) DefaultAnswerModel(ctx context.Context, kb string) (string, error) {
	id, owner, err := a.s.resolveChatModelID(ctx, &types.QARequest{}, []string{kb}, nil)
	tenant, ok := types.TenantIDFromContext(ctx)
	if err != nil || !ok || owner != tenant {
		return "", quality.ErrUnavailable
	}
	return id, nil
}

func (a *qualityAdapter) GenerationHash() string {
	cfg := a.s.cfg.Conversation
	return quality.Fingerprint(
		[]any{
			"quick-answer-v1",
			cfg.Summary,
			cfg.EnableRewrite,
			cfg.EnableQueryExpansion,
			cfg.RewritePromptSystem,
			cfg.RewritePromptUser,
			cfg.FallbackStrategy,
			cfg.FallbackPrompt,
			cfg.FallbackResponse,
		},
	)
}

func (a *qualityAdapter) Answer(
	ctx context.Context,
	p quality.Plan,
	model string,
	effective bool,
) (quality.Answer, error) {
	if !types.PrivateEvaluation(ctx) || len(p.Targets) != 1 || p.Profile != retrieval.Quick {
		return quality.Answer{}, quality.ErrDenied
	}
	cm := probeChat(p)
	cfg := a.s.cfg.Conversation
	cm.ChatModelID = model
	cm.ChatModelTenantID = cm.TenantID
	cm.HistoryLoaded = true
	cm.EnableRewrite = cfg.EnableRewrite && !effective
	cm.EnableQueryExpansion = cfg.EnableQueryExpansion && !effective
	cm.RewritePromptSystem = cfg.RewritePromptSystem
	cm.RewritePromptUser = cfg.RewritePromptUser
	cm.FallbackStrategy = types.FallbackStrategy(cfg.FallbackStrategy)
	cm.FallbackResponse = cfg.FallbackResponse
	cm.FallbackPrompt = cfg.FallbackPrompt
	cm.SummaryConfig = types.SummaryConfig{
		Prompt:              cfg.Summary.Prompt,
		ContextTemplate:     cfg.Summary.ContextTemplate,
		Temperature:         cfg.Summary.Temperature,
		NoMatchPrefix:       cfg.Summary.NoMatchPrefix,
		MaxCompletionTokens: cfg.Summary.MaxCompletionTokens,
		Thinking:            cfg.Summary.Thinking,
	}
	cm.Language = types.LanguageNameFromContext(ctx)
	bus := event.NewEventBus()
	cm.EventBus = bus.AsEventBusInterface()
	var mu sync.Mutex
	done := make(chan error, 1)
	var answer quality.Answer
	ended := false
	end := func(err error) {
		if !ended {
			ended = true
			done <- err
		}
	}
	bus.On(event.EventError, func(context.Context, event.Event) error {
		mu.Lock()
		defer mu.Unlock()
		end(quality.ErrUnavailable)
		return nil
	})
	bus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		mu.Lock()
		defer mu.Unlock()
		chunk, ok := evt.Data.(event.AgentFinalAnswerData)
		if !ok || ended {
			return nil
		}
		if chunk.Replace {
			answer.Text = ""
		}
		if len(answer.Text)+len(chunk.Content) > 64<<10 {
			end(quality.ErrInvalid)
			return nil
		}
		answer.Text += chunk.Content
		answer.Fallback = answer.Fallback || chunk.IsFallback
		answer.Truncated = answer.Truncated || chunk.Truncated
		if chunk.Done {
			end(nil)
		}
		return nil
	})
	if err := a.s.KnowledgeQAByEvent(ctx, cm, knowledgeRAGPlan(cm, true, effective, true)); err != nil {
		return quality.Answer{}, err
	}
	select {
	case err := <-done:
		return answer, err
	case <-ctx.Done():
		return quality.Answer{}, ctx.Err()
	}
}

func (a *qualityAdapter) Fuse(
	ctx context.Context,
	vector, keyword [][]*types.IndexWithScore,
	cfg *types.RetrievalConfig,
) []*types.IndexWithScore {
	return fuseOrDeduplicate(ctx, vector, keyword, cfg)
}
