package access

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// KBSharePermissions resolves member-mode policy and legacy organization
// grants for one caller during one operation. It does not infer access from
// owning a workspace or using a shared agent. Callers retain their own policy for lookup failures (abort or filter).
// Create a new instance for each operation; it is not a cross-request cache and
// must not be shared between goroutines.
type KBSharePermissions struct {
	ctx      context.Context
	lookup   KBShareLookup
	tenantID uint64
	role     types.TenantRole
	results  map[string]kbSharePermission
	members  map[string]kbSharePermission
}

type kbSharePermission struct {
	role   types.OrgMemberRole
	shared bool
	err    error
}

// NewKBSharePermissions creates a request-local permission cache.
func NewKBSharePermissions(
	ctx context.Context,
	lookup KBShareLookup,
	tenantID uint64,
	role types.TenantRole,
) *KBSharePermissions {
	return &KBSharePermissions{
		ctx:      ctx,
		lookup:   lookup,
		tenantID: tenantID,
		role:     role,
		results:  make(map[string]kbSharePermission),
		members:  make(map[string]kbSharePermission),
	}
}

func (p *KBSharePermissions) memberPermission(kbID string) (types.OrgMemberRole, bool, error) {
	result, ok := p.members[kbID]
	if !ok {
		caller := types.CallerFromContext(p.ctx)
		if caller.TenantID != p.tenantID {
			caller = types.Caller{TenantID: p.tenantID, Role: p.role}
		}
		result.role, result.shared, result.err = CheckMemberKB(p.ctx, p.lookup, kbID, caller)
		p.members[kbID] = result
	}
	return result.role, result.shared, result.err
}

// Permission caches both grants and failures so multiple documents/chunks in a
// KB observe the same decision, without repeating the membership queries.
func (p *KBSharePermissions) Permission(kbID string) (types.OrgMemberRole, bool, error) {
	if kbID == "" || p.tenantID == 0 {
		return "", false, nil
	}
	if role, scoped, err := p.memberPermission(kbID); scoped || err != nil {
		return role, role.IsValid(), err
	}
	if p.lookup == nil {
		return "", false, nil
	}
	result, ok := p.results[kbID]
	if !ok {
		result.role, result.shared, result.err = p.lookup.CheckTenantKBPermission(p.ctx, kbID, p.tenantID, p.role)
		p.results[kbID] = result
	}
	return result.role, result.shared, result.err
}

// Check tests the required role against the cached sharing permission.
func (p *KBSharePermissions) Check(kbID string, required types.OrgMemberRole) (bool, error) {
	role, shared, err := p.Permission(kbID)
	return err == nil && shared && role.IsValid() && required.IsValid() && role.HasPermission(required), err
}
