package session

import (
	"context"
	stderrors "errors"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

func (h *Handler) quickChatKnowledgeBase(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, id); err != nil {
		return nil, err
	}
	kb, err := h.knowledgebaseService.GetKnowledgeBaseByIDOnly(ctx, id)
	if stderrors.Is(err, repository.ErrKnowledgeBaseNotFound) || (err == nil && kb == nil) {
		return nil, errors.NewNotFoundError("knowledge base not found")
	}
	if err != nil {
		return nil, errors.NewInternalServerError("could not load the initial knowledge base")
	}
	allowed, err := access.NewKBPermissions(ctx, h.kbShareService).Check(id, kb.TenantID, types.OrgRoleViewer)
	if err != nil {
		return nil, errors.NewInternalServerError("could not check access to the initial knowledge base")
	}
	if !allowed {
		return nil, errors.NewForbiddenError("permission denied to access the initial knowledge base")
	}
	return kb, nil
}

// A stale client must not cause the first turn to fall back to an agent's
// wider default KB scope. Subsequent turns use the ordinary chat contract.
func (h *Handler) validateInitialQuickChatScope(
	ctx context.Context,
	session *types.Session,
	req *CreateKnowledgeQARequest,
	kbIDs, knowledgeIDs []string,
) error {
	id := session.InitialKnowledgeBaseID
	if id == "" || session.LastRequestState != nil {
		return nil
	}
	if req.AgentID != types.BuiltinQuickAnswerID || req.AgentEnabled || req.AgentSourceTenantID != 0 ||
		len(kbIDs) != 1 || kbIDs[0] != id {
		return errors.NewBadRequestError("the first question must use Quick Answer and the initial knowledge base")
	}
	kb, err := h.quickChatKnowledgeBase(ctx, id)
	if err != nil {
		return err
	}
	return h.validateInitialQuickChatReferences(ctx, kb, req, knowledgeIDs)
}

func (h *Handler) validateInitialQuickChatReferences(
	ctx context.Context,
	kb *types.KnowledgeBase,
	req *CreateKnowledgeQARequest,
	knowledgeIDs []string,
) error {
	invalid := errors.NewBadRequestError("first-question files and tags must belong to the initial knowledge base")
	for _, item := range req.MentionedItems {
		if (item.Type == "file" || item.Type == "tag") && item.KBID != "" && item.KBID != kb.ID {
			return invalid
		}
	}
	const batchSize = 100
	for start := 0; start < len(knowledgeIDs); start += batchSize {
		ids := knowledgeIDs[start:min(start+batchSize, len(knowledgeIDs))]
		documents, err := h.knowledgeService.GetKnowledgeBatch(ctx, kb.TenantID, ids)
		if err != nil {
			return errors.NewInternalServerError("could not verify first-question files")
		}
		if len(documents) != len(ids) {
			return invalid
		}
		for _, document := range documents {
			if document == nil || document.KnowledgeBaseID != kb.ID {
				return invalid
			}
		}
	}
	tagIDs := dedupRequestStrings(append(mentionedIDsByType(req.MentionedItems, "tag"), req.TagIDs...))
	for start := 0; start < len(tagIDs); start += batchSize {
		ids := tagIDs[start:min(start+batchSize, len(tagIDs))]
		tags, err := h.tagRepository.GetByIDs(ctx, kb.TenantID, ids)
		if err != nil {
			return errors.NewInternalServerError("could not verify first-question tags")
		}
		if len(tags) != len(ids) {
			return invalid
		}
		for _, tag := range tags {
			if tag == nil || tag.KnowledgeBaseID != kb.ID {
				return invalid
			}
		}
	}
	return nil
}

// The agent endpoint dispatches according to the resolved configuration.
func resolveAgentQAMode(session *types.Session, req *CreateKnowledgeQARequest, agent *types.CustomAgent) (bool, error) {
	enabled := req.AgentEnabled
	if agent != nil {
		enabled = agent.IsAgentMode()
	}
	if enabled && session.InitialKnowledgeBaseID != "" && session.LastRequestState == nil {
		return false, errors.NewBadRequestError(
			"the first question must use Quick Answer and the initial knowledge base",
		)
	}
	return enabled, nil
}
