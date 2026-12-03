package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// resolveChatModelForOwner preserves enterprise agent/request precedence while
// carrying the separately authorized model owner to initialization boundaries.
func (s *sessionService) resolveChatModelForOwner(
	ctx context.Context, req *types.QARequest, knowledgeBaseIDs, knowledgeIDs []string,
) (string, uint64, error) {
	tenant, _ := types.TenantIDFromContext(ctx)
	summaryModelID := strings.TrimSpace(req.SummaryModelID)
	configuredAgentModelID := ""
	if req.SharedAgentReadOnly {
		// A shared agent cannot choose another model in its owner's workspace.
		summaryModelID = ""
	}
	if req.CustomAgent != nil {
		configuredAgentModelID = strings.TrimSpace(req.CustomAgent.Config.ModelID)
		if configuredAgentModelID != "" {
			model, err := s.modelService.GetModelByID(ctx, configuredAgentModelID)
			if err != nil || model == nil || model.Type != types.ModelTypeKnowledgeQA {
				return "", 0, fmt.Errorf("configured chat model %s is unavailable for agent %s",
					configuredAgentModelID, req.CustomAgent.ID)
			}
		}
		// Empty agent configuration continues to inherit enterprise defaults.
	}
	if summaryModelID != "" {
		model, err := s.modelService.GetModelByID(ctx, summaryModelID)
		if err == nil && model != nil && model.Type == types.ModelTypeKnowledgeQA {
			return summaryModelID, tenant, nil
		}
		logger.Warnf(ctx, "Request provided invalid summary model ID %s, falling back", summaryModelID)
	}
	if configuredAgentModelID != "" {
		return configuredAgentModelID, tenant, nil
	}
	return s.selectChatModelForOwner(ctx, knowledgeBaseIDs, knowledgeIDs)
}

func (s *sessionService) selectChatModelForOwner(
	ctx context.Context, knowledgeBaseIDs, knowledgeIDs []string,
) (string, uint64, error) {
	tenant, _ := types.TenantIDFromContext(ctx)
	if len(knowledgeBaseIDs) == 0 && len(knowledgeIDs) > 0 {
		knowledge, err := s.knowledgeService.GetKnowledgeBatchWithSharedAccess(ctx, tenant, knowledgeIDs)
		if err != nil {
			return "", 0, fmt.Errorf("resolve knowledge bases for chat model: %w", err)
		}
		for _, item := range knowledge {
			if item != nil && item.KnowledgeBaseID != "" {
				knowledgeBaseIDs = append(knowledgeBaseIDs, item.KnowledgeBaseID)
			}
		}
		knowledgeBaseIDs = uniqueNonEmptyStrings(knowledgeBaseIDs)
	}

	// Authorize against the original caller before looking up a private model.
	// Owner execution scope never mints a KB/document grant.
	permissions := kbReadPermissions(ctx, s.kbShareService)
	var firstKB *types.KnowledgeBase
	for _, kbID := range knowledgeBaseIDs {
		kb, err := s.knowledgeBaseService.GetKnowledgeBaseByID(ctx, kbID)
		if err != nil || kb == nil {
			logger.Warnf(ctx, "Failed to get knowledge base %s for chat model: %v", kbID, err)
			continue
		}
		allowed, err := permissions.Check(kb.ID, kb.TenantID, types.OrgRoleViewer)
		if err != nil || !allowed {
			logger.Warnf(ctx, "Cannot use chat model from inaccessible knowledge base %s", kb.ID)
			continue
		}
		if firstKB == nil {
			firstKB = kb
		}
		if kb.SummaryModelID == "" {
			continue
		}
		modelCtx := types.WithExecutionTenant(ctx, kb.TenantID)
		model, err := s.modelService.GetModelByID(modelCtx, kb.SummaryModelID)
		if err == nil && model != nil && model.Source == types.ModelSourceRemote {
			return kb.SummaryModelID, kb.TenantID, nil
		}
	}
	if firstKB != nil && firstKB.SummaryModelID != "" {
		return firstKB.SummaryModelID, firstKB.TenantID, nil
	}

	// Keep local enterprise inheritance before the legacy first-model fallback.
	if s.modelPolicy != nil {
		if id := s.modelPolicy.ResolveChatModelID(ctx); id != "" {
			return id, tenant, nil
		}
	}
	models, err := s.modelService.ListModels(ctx)
	if err != nil {
		return "", 0, fmt.Errorf("failed to list models: %w", err)
	}
	for _, model := range models {
		if model != nil && model.Type == types.ModelTypeKnowledgeQA {
			return model.ID, tenant, nil
		}
	}
	return "", 0, fmt.Errorf("no chat model ID available: no accessible knowledge base model or available models")
}
