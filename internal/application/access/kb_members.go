package access

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// KBMemberPolicyLookup is an optional extension to KBShareLookup. A scoped
// result replaces all workspace, organization and shared-agent shortcuts.
type KBMemberPolicyLookup interface {
	CheckMemberKB(ctx context.Context, kbID string, caller types.Caller) (permission types.OrgMemberRole, scoped bool, err error)
}

type kbGrantState struct {
	grants  []kbGrant
	members KBMemberPolicyLookup
}

func kbGrantsFromContext(ctx context.Context) kbGrantState {
	state, _ := ctx.Value(types.KBGrantsContextKey).(kbGrantState)
	return state
}

func withKBGrants(ctx context.Context, grants []kbGrant) context.Context {
	state := kbGrantsFromContext(ctx)
	state.grants = grants
	return context.WithValue(ctx, types.KBGrantsContextKey, state)
}

// WithKBMemberPolicyLookup attaches the same policy to grant-only consumers.
// It uses the grant context key so the resolver survives logger.CloneContext.
func WithKBMemberPolicyLookup(ctx context.Context, lookup KBMemberPolicyLookup) context.Context {
	if lookup == nil {
		return ctx
	}
	state := kbGrantsFromContext(ctx)
	state.members = lookup
	return context.WithValue(ctx, types.KBGrantsContextKey, state)
}

func kbMemberLookup(ctx context.Context, lookup KBShareLookup) KBMemberPolicyLookup {
	if members, ok := lookup.(KBMemberPolicyLookup); ok {
		return members
	}
	return kbGrantsFromContext(ctx).members
}

// CheckMemberKB returns the caller's effective permission in member mode.
// A scoped result with no permission is a denial. Callers must fail closed on
// a lookup error. Without an extension, legacy fakes retain their behavior.
func CheckMemberKB(ctx context.Context, lookup KBShareLookup, kbID string, caller types.Caller) (types.OrgMemberRole, bool, error) {
	return checkMemberKB(ctx, kbMemberLookup(ctx, lookup), kbID, caller)
}

func checkMemberKB(ctx context.Context, lookup KBMemberPolicyLookup, kbID string, caller types.Caller) (types.OrgMemberRole, bool, error) {
	if lookup == nil {
		return "", false, nil
	}
	permission, scoped, err := lookup.CheckMemberKB(ctx, kbID, caller.Normalize())
	if err != nil || !scoped {
		return "", scoped, err
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kbID); err != nil {
		return "", true, err
	}
	return permission, true, nil
}
