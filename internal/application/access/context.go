package access

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// Context grants contain values, not mutable KB objects. Deriving a context
// copies the grant slice so parallel search branches cannot widen each other.
type kbGrant struct {
	caller     types.Caller
	kbID       string
	tenantID   uint64
	permission types.OrgMemberRole
	task       bool
}

type agentGrant struct {
	caller types.Caller
	scope  types.SharedAgentKBScope
}

// WithSharedAgent scopes execution after the caller has authorized this exact
// agent. Only its configured KBs receive read access; other source-tenant KBs
// and the source tenant's organization memberships are not inherited.
func WithSharedAgent(ctx context.Context, agent *types.CustomAgent) context.Context {
	grant := agentGrant{caller: types.CallerFromContext(ctx), scope: types.NewSharedAgentKBScope(agent)}
	ctx = context.WithValue(ctx, types.SharedAgentGrantContextKey, grant)
	if agent == nil {
		return ctx
	}
	return types.WithExecutionTenant(ctx, agent.TenantID)
}

// HasKBGrant checks only previously resolved resource access. It never infers
// ownership from the execution tenant, and always reapplies API-key scope.
func HasKBGrant(ctx context.Context, kbID string, tenantID uint64, required types.OrgMemberRole) bool {
	if !required.IsValid() || types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kbID) != nil {
		return false
	}
	caller := types.CallerFromContext(ctx)
	if kbID == "" || tenantID == 0 {
		return false
	}
	exact, task := exactKBGrant(ctx, caller, kbID, tenantID, required)
	if task {
		return true
	}
	role, scoped, err := CheckMemberKB(ctx, nil, kbID, caller)
	if err != nil {
		return false
	}
	if scoped {
		return exact && role.IsValid() && role.HasPermission(required)
	}
	if exact {
		return true
	}
	return hasSharedAgentKBGrant(ctx, caller, kbID, tenantID, required)
}

func hasSharedAgentKBGrant(ctx context.Context, caller types.Caller, kbID string, tenantID uint64, required types.OrgMemberRole) bool {
	grant, ok := ctx.Value(types.SharedAgentGrantContextKey).(agentGrant)
	return ok && caller.TenantID != 0 && required == types.OrgRoleViewer && grant.caller == caller &&
		grant.scope.Allows(kbID, tenantID)
}

func exactKBGrant(ctx context.Context, caller types.Caller, kbID string, tenantID uint64, required types.OrgMemberRole) (exact, task bool) {
	for _, grant := range kbGrantsFromContext(ctx).grants {
		if (caller.TenantID != 0 || grant.task) && grant.caller == caller && grant.kbID == kbID &&
			grant.tenantID == tenantID && grant.permission.HasPermission(required) {
			if grant.task {
				return true, true
			}
			exact = true
		}
	}
	return exact, false
}

// KBPermissions combines caller ownership, exact context grants and organization
// shares for one service operation. Pass nil shares when that entry point does
// not permit organization expansion (for example, a caller without a user).
type KBPermissions struct {
	ctx    context.Context
	caller types.Caller
	shares *KBSharePermissions
}

// NewKBPermissions resolves reads for one caller and operation.
func NewKBPermissions(ctx context.Context, shares KBShareLookup) *KBPermissions {
	caller := types.CallerFromContext(ctx)
	return &KBPermissions{
		ctx:    ctx,
		caller: caller,
		shares: NewKBSharePermissions(ctx, shares, caller.TenantID, caller.Role),
	}
}

// Check combines caller ownership, exact grants and organization sharing.
func (p *KBPermissions) Check(kbID string, ownerTenantID uint64, required types.OrgMemberRole) (bool, error) {
	if kbID == "" || ownerTenantID == 0 || !required.IsValid() {
		return false, nil
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(p.ctx, kbID); err != nil {
		return false, err
	}
	exact, task := exactKBGrant(p.ctx, p.caller, kbID, ownerTenantID, required)
	if task {
		return true, nil
	}
	role, scoped, err := p.shares.memberPermission(kbID)
	if err != nil || scoped {
		return err == nil && role.IsValid() && role.HasPermission(required) &&
			(required == types.OrgRoleViewer || exact), err
	}
	if (p.caller.TenantID == ownerTenantID && required == types.OrgRoleViewer) || exact ||
		hasSharedAgentKBGrant(p.ctx, p.caller, kbID, ownerTenantID, required) {
		return true, nil
	}
	if p.caller.TenantID == 0 || p.caller.TenantID == ownerTenantID {
		return false, nil
	}
	return p.shares.Check(kbID, required)
}
