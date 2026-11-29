package session

import (
	"context"
	stderrors "errors"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

func (h *Handler) requireQuickChatKnowledgeBase(ctx context.Context, id string) error {
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, id); err != nil {
		return err
	}
	kb, err := h.knowledgebaseService.GetKnowledgeBaseByIDOnly(ctx, id)
	if stderrors.Is(err, repository.ErrKnowledgeBaseNotFound) || (err == nil && kb == nil) {
		return errors.NewNotFoundError("knowledge base not found")
	}
	if err != nil {
		return errors.NewInternalServerError("could not load the initial knowledge base")
	}
	allowed, err := access.NewKBPermissions(ctx, h.kbShareService).Check(id, kb.TenantID, types.OrgRoleViewer)
	if err != nil {
		return errors.NewInternalServerError("could not check access to the initial knowledge base")
	}
	if !allowed {
		return errors.NewForbiddenError("permission denied to access the initial knowledge base")
	}
	return nil
}

// A stale client must not cause the first turn to fall back to an agent's
// wider default KB scope. Subsequent turns use the ordinary chat contract.
func (h *Handler) validateInitialQuickChatScope(ctx context.Context, session *types.Session, req *CreateKnowledgeQARequest, kbIDs []string) error {
	id := session.InitialKnowledgeBaseID
	if id == "" || session.LastRequestState != nil {
		return nil
	}
	if req.AgentID != types.BuiltinQuickAnswerID || req.AgentEnabled || req.AgentSourceTenantID != 0 ||
		len(kbIDs) != 1 || kbIDs[0] != id {
		return errors.NewBadRequestError("the first question must use Quick Answer and the initial knowledge base")
	}
	return h.requireQuickChatKnowledgeBase(ctx, id)
}
