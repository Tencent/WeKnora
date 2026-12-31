package service

import (
	"context"
	"encoding/json"

	"github.com/Tencent/WeKnora/internal/types"
)

// agentWikiWriteTool sits inside the confirmation wrapper. Check the actor
// and ceiling after any approval wait, immediately before the mutation.
// A change in the ceiling requires a new turn with the new approval policy.
type agentWikiWriteTool struct {
	types.Tool
	service   *agentService
	caller    types.Caller
	apiKey    bool
	assistant bool
	level     types.AssistantAccessLevel
}

func (s *agentService) guardWikiWrite(ctx context.Context, cfg *types.AgentConfig, tool types.Tool) types.Tool {
	_, apiKey := types.TenantAPIKeyScopeFromContext(ctx)
	child, err := delegatedConfigFromBinding(ctx)
	if err != nil {
		return &agentWikiWriteTool{Tool: tool}
	}
	return &agentWikiWriteTool{
		Tool: tool, service: s, caller: types.CallerFromContext(ctx), apiKey: apiKey, level: cfg.AssistantAccess,
		assistant: cfg.OperationsAgentID != "" || (child != nil && child.AssistantParent),
	}
}

func (t *agentWikiWriteTool) allowed(ctx context.Context) bool {
	if t.caller.TenantID == 0 || t.level == types.AssistantAccessReadOnly {
		return false
	}
	if !t.apiKey {
		if t.caller.UserID == "" || t.service.userRepo == nil {
			return false
		}
		u, err := t.service.userRepo.GetUserByID(ctx, t.caller.UserID)
		if err != nil || u == nil || u.ID != t.caller.UserID || !u.IsActive {
			return false
		}
	}
	if !t.assistant {
		return true
	}
	if t.service.tenantService == nil {
		return false
	}
	tenant, err := t.service.tenantService.GetTenantByID(ctx, t.caller.TenantID)
	return err == nil && tenant != nil && tenant.ID == t.caller.TenantID &&
		tenant.AssistantConfig.EffectiveAccessLevel(t.level) == t.level
}

func (t *agentWikiWriteTool) Execute(ctx context.Context, args json.RawMessage) (*types.ToolResult, error) {
	if !t.allowed(ctx) {
		return &types.ToolResult{
			Success: false,
			Error:   "Wiki write access is no longer available. Start a new authorized turn.",
		}, nil
	}
	return t.Tool.Execute(ctx, args)
}

// Preserve the underlying tool's KB-scoped session approval.
func (t *agentWikiWriteTool) ApprovalGrant(ctx context.Context, args json.RawMessage) (string, string) {
	if inner, ok := t.Tool.(interface {
		ApprovalGrant(context.Context, json.RawMessage) (string, string)
	}); ok {
		return inner.ApprovalGrant(ctx, args)
	}
	return "", ""
}
