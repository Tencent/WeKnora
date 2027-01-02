package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// applyRequestReasoningEffort only changes runtime options, never the saved agent.
// Empty requests preserve both the graded default and legacy Thinking boolean.
func applyRequestReasoningEffort(override string, thinking **bool, effort *string) {
	level, ok := api.ParseReasoningEffort(override)
	if !ok || level == "" {
		return
	}
	enabled := level.Enabled()
	*thinking = &enabled
	*effort = string(level)
}

// summaryConfigFromConfig copies conversation.summary from config.yaml into the
// per-request summary settings. Knowledge QA and evaluation both start from it,
// so the sampling options the chat pipeline forwards (top_p, frequency and
// presence penalty, seed) are no longer dropped.
func summaryConfigFromConfig(c *config.SummaryConfig) types.SummaryConfig {
	if c == nil {
		return types.SummaryConfig{}
	}
	out := types.SummaryConfig{
		MaxTokens:           c.MaxTokens,
		RepeatPenalty:       c.RepeatPenalty,
		TopK:                c.TopK,
		TopP:                c.TopP,
		FrequencyPenalty:    c.FrequencyPenalty,
		PresencePenalty:     c.PresencePenalty,
		Prompt:              c.Prompt,
		ContextTemplate:     c.ContextTemplate,
		NoMatchPrefix:       c.NoMatchPrefix,
		Seed:                c.Seed,
		MaxCompletionTokens: c.MaxCompletionTokens,
		Thinking:            c.Thinking,
	}
	if c.Temperature != nil && *c.Temperature >= 0 {
		out.Temperature = *c.Temperature
		out.TemperatureSet = true
	}
	return out
}

// ---------------------------------------------------------------------------
// Shared QA helpers: KB resolution, model resolution, retrieval tenant
// ---------------------------------------------------------------------------

// resolveKnowledgeBases resolves the effective knowledge base IDs and knowledge IDs
// for a QA request. Priority:
//  1. Explicit @mentions (request-specified kbIDs / knowledgeIDs)
//  2. RetrieveKBOnlyWhenMentioned -> disable KB if no mention
//  3. Agent's configured knowledge bases (via KBSelectionMode)
func (s *sessionService) resolveKnowledgeBases(
	ctx context.Context,
	req *types.QARequest,
) (kbIDs []string, knowledgeIDs []string, err error) {
	kbIDs = req.KnowledgeBaseIDs
	knowledgeIDs = req.KnowledgeIDs
	requestedKBIDs := append([]string(nil), req.KnowledgeBaseIDs...)
	customAgent := req.CustomAgent

	hasExplicitMention := len(kbIDs) > 0 || len(knowledgeIDs) > 0 || len(req.TagScopes) > 0
	// Embed visitors use the channel agent's retrieval settings even when
	// the agent belongs to the same tenant as the visitor's session.
	if hasExplicitMention && types.PrincipalAuthSourceFromContext(ctx) == types.AuthSourceEmbed {
		return nil, nil, access.ErrForbidden
	}
	if customAgent != nil {
		logger.Infof(ctx, "KB resolution: hasExplicitMention=%v, RetrieveKBOnlyWhenMentioned=%v, KBSelectionMode=%s",
			hasExplicitMention, customAgent.Config.RetrieveKBOnlyWhenMentioned, customAgent.Config.KBSelectionMode)
	}

	if hasExplicitMention {
		logger.Infof(ctx, "Using request-specified targets: kbs=%v, docs=%v", kbIDs, knowledgeIDs)
		// When using a shared agent, restrict @mentions to the agent's allowed KB scope
		// to prevent users from injecting KB/knowledge IDs outside the agent's configured range.
		if customAgent != nil && req.Session != nil && req.Session.TenantID != customAgent.TenantID {
			kbIDs, knowledgeIDs = s.restrictMentionsToAgentScope(ctx, customAgent, req.Session.TenantID, kbIDs, knowledgeIDs)
			req.TagScopes = s.restrictTagScopesToAgentScope(ctx, customAgent, req.Session.TenantID, req.TagScopes)
		}
	} else if customAgent != nil && customAgent.Config.RetrieveKBOnlyWhenMentioned {
		kbIDs = nil
		knowledgeIDs = nil
		if anchor := s.questionOriginAnchor(ctx, customAgent, req); anchor != "" {
			// Picking a suggestion generated from a base the agent may read
			// selects that base, as an @mention would.
			kbIDs = []string{anchor}
			logger.Infof(ctx, "RetrieveKBOnlyWhenMentioned: retrieving from the picked suggestion's knowledge base %s",
				secutils.SanitizeForLog(anchor))
		} else {
			logger.Infof(ctx, "RetrieveKBOnlyWhenMentioned is enabled and no @ mention found, "+
				"KB retrieval disabled for this request")
		}
	} else if customAgent != nil {
		kbIDs = s.resolveKnowledgeBasesFromAgent(ctx, customAgent, req.Session.TenantID)
	}

	if err := types.AuthorizeTenantAPIKeyKnowledgeTargets(ctx, requestedKBIDs, req.KnowledgeIDs); err != nil {
		return nil, nil, err
	}
	kbIDs, err = types.FilterKnowledgeBasesForTenantAPIKeyScope(ctx, requestedKBIDs, kbIDs)
	if err != nil {
		return nil, nil, err
	}
	return kbIDs, knowledgeIDs, nil
}

// questionOriginAnchor returns the knowledge base a picked suggested question
// came from when the agent is allowed to read it, or "" otherwise. It lets a
// suggestion work for an agent that retrieves only on @mention, without
// reaching any base outside the agent's configured scope.
func (s *sessionService) questionOriginAnchor(
	ctx context.Context, agent *types.CustomAgent, req *types.QARequest,
) string {
	if req.QuestionOrigin == nil || req.Session == nil {
		return ""
	}
	kbID := strings.TrimSpace(req.QuestionOrigin.KnowledgeBaseID)
	if kbID == "" || !slices.Contains(s.resolveKnowledgeBasesFromAgent(ctx, agent, req.Session.TenantID), kbID) {
		return ""
	}
	return kbID
}

func (s *sessionService) restrictTagScopesToAgentScope(
	ctx context.Context,
	agent *types.CustomAgent,
	sessionTenantID uint64,
	tagScopes []types.TagScope,
) []types.TagScope {
	if len(tagScopes) == 0 {
		return nil
	}
	allowedKBIDs := s.resolveKnowledgeBasesFromAgent(ctx, agent, sessionTenantID)
	allowedSet := make(map[string]bool, len(allowedKBIDs))
	for _, id := range allowedKBIDs {
		allowedSet[id] = true
	}
	filtered := make([]types.TagScope, 0, len(tagScopes))
	for _, scope := range tagScopes {
		if allowedSet[scope.KnowledgeBaseID] {
			filtered = append(filtered, scope)
			continue
		}
		logger.Warnf(ctx, "Blocking @mentioned tag scope for KB %s: not in shared agent's allowed scope", scope.KnowledgeBaseID)
	}
	return filtered
}

// resolveChatModelID resolves the effective chat model ID and its execution tenant.
// KB-derived models are scoped only after checking read access to the KB.
//
// When a user-configured agent is selected, its model configuration must be
// complete and valid. The internal wiki fixer is the one exception: it is not
// exposed in the agent UI, so an empty model_id falls back to KB/system model
// selection. A request-level override may choose another valid model for this
// request, but it must not make an unconfigured or stale agent appear usable.
//
// Without an agent, the KB / system fallback remains
// available for non-agent callers.
func (s *sessionService) resolveChatModelID(
	ctx context.Context,
	req *types.QARequest,
	knowledgeBaseIDs []string,
	knowledgeIDs []string,
) (string, uint64, error) {
	summaryModelID := req.SummaryModelID
	customAgent := req.CustomAgent
	tenantID, _ := types.TenantIDFromContext(ctx)
	configuredAgentModelID := ""
	// A shared agent runs in its owner's workspace, where an override could
	// pick any of the owner's models rather than the one the agent was
	// configured with.
	if req.SharedAgentReadOnly {
		summaryModelID = ""
	}

	if customAgent != nil {
		configuredAgentModelID = strings.TrimSpace(customAgent.Config.ModelID)
		if configuredAgentModelID == "" && !types.UsesWorkspaceModelFallback(customAgent) {
			return "", 0, fmt.Errorf("chat model is not configured: please set model_id on agent %s", customAgent.ID)
		}
		if configuredAgentModelID != "" {
			model, err := s.modelService.GetModelByID(ctx, configuredAgentModelID)
			if err != nil || model == nil || model.Type != types.ModelTypeKnowledgeQA {
				return "", 0, fmt.Errorf(
					"configured chat model %s is unavailable for agent %s", configuredAgentModelID, customAgent.ID,
				)
			}
		} else {
			// Internal built-in agents are omitted from the agent-management
			// list, so they cannot receive a user-configured model_id; resolve
			// it from the current KB or the system KnowledgeQA fallback below.
			logger.Infof(ctx, "No model_id configured for internal agent %s, using KB/system fallback", customAgent.ID)
		}
	}

	summaryModelID = strings.TrimSpace(summaryModelID)
	if summaryModelID != "" {
		if model, err := s.modelService.GetModelByID(ctx, summaryModelID); err == nil && model != nil &&
			model.Type == types.ModelTypeKnowledgeQA {
			logger.Infof(ctx, "Using request's summary model override: %s", summaryModelID)
			return summaryModelID, tenantID, nil
		}
		logger.Warnf(ctx, "Request provided invalid summary model ID %s, falling back", summaryModelID)
	}
	if configuredAgentModelID != "" {
		logger.Infof(ctx, "Using custom agent's model_id: %s", configuredAgentModelID)
		return configuredAgentModelID, tenantID, nil
	}
	return s.selectChatModelID(ctx, knowledgeBaseIDs, knowledgeIDs)
}

// resolveRetrievalTenantID determines the tenant ID to use for retrieval scope.
// Priority: agent's tenant > context tenant > session tenant.
func (s *sessionService) resolveRetrievalTenantID(
	ctx context.Context,
	req *types.QARequest,
) uint64 {
	session := req.Session
	customAgent := req.CustomAgent

	retrievalTenantID := session.TenantID
	if customAgent != nil && customAgent.TenantID != 0 {
		retrievalTenantID = customAgent.TenantID
		logger.Infof(ctx, "Using agent tenant %d for retrieval scope", retrievalTenantID)
	} else if v := ctx.Value(types.TenantIDContextKey); v != nil {
		if tid, ok := v.(uint64); ok && tid != 0 {
			retrievalTenantID = tid
			logger.Infof(ctx, "Using effective tenant %d for retrieval from context", retrievalTenantID)
		}
	}
	return retrievalTenantID
}

// applyAgentOverridesToChatManage applies custom agent configuration overrides
// to a ChatManage object that was initialized with system defaults.
// This covers: system prompt, context template, temperature, max tokens, thinking,
// citation output, retrieval thresholds, rewrite settings, fallback settings, FAQ strategy,
// and history turns.
func (s *sessionService) applyAgentOverridesToChatManage(
	ctx context.Context,
	customAgent *types.CustomAgent,
	cm *types.ChatManage,
) {
	if customAgent == nil {
		return
	}

	// Ensure defaults are set
	customAgent.EnsureDefaults()

	// Resolve inherited templates at request time; saved custom text remains authoritative.
	systemPrompt, contextTemplate := s.cfg.ResolveCustomAgentPrompts(customAgent)
	if systemPrompt != "" {
		cm.SummaryConfig.Prompt = systemPrompt
		logger.Infof(ctx, "Using custom agent's system_prompt")
	}
	if contextTemplate != "" {
		cm.SummaryConfig.ContextTemplate = contextTemplate
		logger.Infof(ctx, "Using custom agent's context_template")
	}
	if customAgent.Config.Temperature >= 0 {
		cm.SummaryConfig.Temperature = customAgent.Config.Temperature
		cm.SummaryConfig.TemperatureSet = true
		logger.Infof(ctx, "Using custom agent's temperature: %f", customAgent.Config.Temperature)
	}
	if customAgent.Config.MaxCompletionTokens > 0 {
		cm.SummaryConfig.MaxCompletionTokens = customAgent.Config.MaxCompletionTokens
		logger.Infof(ctx, "Using custom agent's max_completion_tokens: %d", customAgent.Config.MaxCompletionTokens)
	}
	// Agent-level thinking setting takes full control (no global fallback).
	// EnsureDefaults pins nil to explicit false so thinking_control wire formats
	// always receive a value.
	cm.SummaryConfig.Thinking = customAgent.Config.Thinking
	cm.SummaryConfig.ReasoningEffort = customAgent.Config.ReasoningEffort
	cm.CitationEnabled = customAgent.Config.CitationEnabled
	if customAgent.Config.Thinking != nil {
		logger.Infof(ctx, "Using custom agent's thinking: %v", *customAgent.Config.Thinking)
	} else {
		logger.Warnf(ctx, "Custom agent thinking is unset after EnsureDefaults; model thinking param will be omitted")
	}

	// Override retrieval strategy settings
	if customAgent.Config.EmbeddingTopK > 0 {
		cm.EmbeddingTopK = customAgent.Config.EmbeddingTopK
	}
	if customAgent.Config.KeywordThreshold > 0 {
		cm.KeywordThreshold = customAgent.Config.KeywordThreshold
	}
	if customAgent.Config.VectorThreshold > 0 {
		cm.VectorThreshold = customAgent.Config.VectorThreshold
	}
	if customAgent.Config.RerankTopK > 0 {
		cm.RerankTopK = customAgent.Config.RerankTopK
	}
	cm.RerankThreshold = customAgent.Config.RerankThreshold
	if customAgent.Config.RerankModelID != "" {
		cm.RerankModelID = customAgent.Config.RerankModelID
	}

	// Override rewrite settings
	cm.EnableRewrite = customAgent.Config.EnableRewrite
	cm.EnableQueryExpansion = customAgent.Config.EnableQueryExpansion
	if customAgent.Config.RewritePromptSystem != "" {
		cm.RewritePromptSystem = customAgent.Config.RewritePromptSystem
	}
	if customAgent.Config.RewritePromptUser != "" {
		cm.RewritePromptUser = customAgent.Config.RewritePromptUser
	}
	if customAgent.Config.QueryUnderstandModelID != "" {
		cm.QueryUnderstandModelID = customAgent.Config.QueryUnderstandModelID
		logger.Infof(ctx, "Using custom agent's query_understand_model_id: %s",
			customAgent.Config.QueryUnderstandModelID)
	}

	// Override fallback settings
	if customAgent.Config.FallbackStrategy != "" {
		cm.FallbackStrategy = types.FallbackStrategy(customAgent.Config.FallbackStrategy)
	}
	if customAgent.Config.FallbackResponse != "" {
		cm.FallbackResponse = customAgent.Config.FallbackResponse
	}
	if customAgent.Config.FallbackPrompt != "" {
		cm.FallbackPrompt = customAgent.Config.FallbackPrompt
	}

	// Override web search settings
	if customAgent.Config.WebSearchMaxResults > 0 {
		cm.WebSearchMaxResults = customAgent.Config.WebSearchMaxResults
	}

	// Override history turns
	if customAgent.Config.HistoryTurns > 0 {
		cm.MaxRounds = customAgent.Config.HistoryTurns
		logger.Infof(ctx, "Using custom agent's history_turns: %d", cm.MaxRounds)
	}
	if !customAgent.Config.MultiTurnEnabled {
		cm.MaxRounds = 0
		logger.Infof(ctx, "Multi-turn disabled by custom agent, clearing history")
	}

	// FAQ strategy settings
	cm.FAQPriorityEnabled = customAgent.Config.FAQPriorityEnabled
	cm.FAQDirectAnswerThreshold = customAgent.Config.FAQDirectAnswerThreshold
	cm.FAQScoreBoost = customAgent.Config.FAQScoreBoost
	if cm.FAQPriorityEnabled {
		logger.Infof(ctx, "FAQ priority enabled: threshold=%.2f, boost=%.2f",
			cm.FAQDirectAnswerThreshold, cm.FAQScoreBoost)
	}

	// Data-analysis pipeline stage (opt-in, default off).
	cm.DataAnalysisEnabled = customAgent.Config.DataAnalysisEnabled
	if cm.DataAnalysisEnabled {
		logger.Infof(ctx, "Data analysis pipeline stage enabled by custom agent")
	}

	if len(customAgent.Config.IntentPrompts) > 0 {
		cm.IntentPromptOverrides = customAgent.Config.IntentPrompts
		logger.Infof(ctx, "Using custom agent's intent_prompts (%d overrides)", len(cm.IntentPromptOverrides))
	}
}

// restrictMentionsToAgentScope filters user-provided @mention targets (KB IDs
// and knowledge IDs) so that only those within the shared agent's allowed KB
// scope are retained. This prevents users from bypassing the agent's
// KBSelectionMode by injecting arbitrary KB/knowledge IDs into the request.
func (s *sessionService) restrictMentionsToAgentScope(
	ctx context.Context,
	agent *types.CustomAgent,
	sessionTenantID uint64,
	kbIDs []string,
	knowledgeIDs []string,
) ([]string, []string) {
	allowedKBIDs := s.resolveKnowledgeBasesFromAgent(ctx, agent, sessionTenantID)
	if len(allowedKBIDs) == 0 {
		logger.Warnf(ctx, "Shared agent has no allowed KBs, blocking all @mentions")
		return nil, nil
	}

	allowedSet := make(map[string]bool, len(allowedKBIDs))
	for _, id := range allowedKBIDs {
		allowedSet[id] = true
	}

	filteredKBs := make([]string, 0, len(kbIDs))
	for _, id := range kbIDs {
		if allowedSet[id] {
			filteredKBs = append(filteredKBs, id)
		} else {
			logger.Warnf(ctx, "Blocking @mentioned KB %s: not in shared agent's allowed scope", id)
		}
	}

	filteredKnowledge := knowledgeIDs
	if len(knowledgeIDs) > 0 {
		knowledgeList, err := s.knowledgeService.GetKnowledgeBatch(ctx, agent.TenantID, knowledgeIDs)
		if err != nil {
			logger.Warnf(ctx, "Failed to validate knowledge IDs against agent scope: %v, blocking all", err)
			filteredKnowledge = nil
		} else {
			filteredKnowledge = make([]string, 0, len(knowledgeList))
			for _, k := range knowledgeList {
				if k != nil && allowedSet[k.KnowledgeBaseID] {
					filteredKnowledge = append(filteredKnowledge, k.ID)
				} else if k != nil {
					logger.Warnf(ctx, "Blocking @mentioned knowledge %s (KB %s): not in shared agent's allowed scope",
						k.ID, k.KnowledgeBaseID)
				}
			}
		}
	}

	logger.Infof(ctx, "Restricted @mentions to agent scope: kbs %d->%d, knowledge %d->%d",
		len(kbIDs), len(filteredKBs), len(knowledgeIDs), len(filteredKnowledge))

	return filteredKBs, filteredKnowledge
}

// resolveKnowledgeQARerankModel fills the KnowledgeQA pipeline's rerank model
// the same way the retrieval API path resolves it (issue #1800): the tenant's
// RetrievalConfig, else the tenant's first rerank model. Nothing populated
// RerankModelID on this path, so the rerank stage skipped with
// "empty_model_id" and quick answers returned the full retrieval order while
// the search API reranked the same tenant setting. Agent overrides win by
// construction — callers only ask here when the override left it empty.
func (s *sessionService) resolveKnowledgeQARerankModel(ctx context.Context, current string) string {
	if current != "" {
		return current
	}
	var rc *types.RetrievalConfig
	if tenantInfo, ok := types.TenantInfoFromContext(ctx); ok && tenantInfo != nil {
		rc = tenantInfo.RetrievalConfig
	}
	modelID, _, err := resolveRerankModelID(ctx, s.modelService, "", rc)
	if err != nil {
		logger.Warnf(ctx, "Rerank model resolution failed, KnowledgeQA runs unranked: %v", err)
		return ""
	}
	return modelID
}
