package session

import (
	"context"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

func validateInitialAgentScope(
	session *types.Session,
	req *CreateKnowledgeQARequest,
	agent *types.CustomAgent,
	sourceTenantID uint64,
) error {
	initial := session.InitialAgent
	if initial == nil || session.LastRequestState != nil {
		return nil
	}
	if req.AgentID != initial.AgentID || req.AgentSourceTenantID != initial.SourceTenantID {
		return errors.NewBadRequestError("the first question must use the initial agent and its source workspace")
	}
	if agent == nil || agent.ID != initial.AgentID || sourceTenantID != initial.SourceTenantID {
		return errors.NewNotFoundError("Initial agent not found")
	}
	return nil
}

// Older accepted requests identify the agent's workspace on the assistant
// message. Only use the latest assistant message, and skip builtins whose
// execution workspace can instead come from a shared knowledge base.
func (h *Handler) restoreLegacyAgentSource(ctx context.Context, session *types.Session) {
	state := session.LastRequestState
	if state == nil || state.AgentSourceTenantID != nil || state.AgentID == "" ||
		types.IsBuiltinAgentID(state.AgentID) || h.messageService == nil {
		return
	}
	message, err := h.messageService.GetLatestAssistantMessage(ctx, session.ID)
	if err != nil || message == nil || message.AgentID != state.AgentID || message.AgentTenantID == 0 {
		return
	}
	source := message.AgentTenantID
	if source == session.TenantID {
		source = 0
	}
	restored := *state
	restored.AgentSourceTenantID = &source
	session.LastRequestState = &restored
}
