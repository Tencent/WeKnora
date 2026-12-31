package access

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// CallerTenantID returns the workspace ID of the authenticated caller, even
// after a shared-resource guard (such as KBAccessRead/KBAccessWrite or
// WithSharedAgent) has switched the execution TenantIDContextKey to the
// resource owner's workspace.
//
// Use CallerTenantID for operations scoped to the caller's own workspace (e.g.
// user pins, favorites, caller sessions, audit actor workspace).
// Use ResourceTenantID for operations targeting the resource owner's workspace
// (e.g. reading/writing wiki pages, chunks, or files in a shared KB).
func CallerTenantID(ctx context.Context) uint64 {
	if caller := types.CallerFromContext(ctx); caller.TenantID != 0 {
		return caller.TenantID
	}
	return types.MustTenantIDFromContext(ctx)
}

// ResourceTenantID returns the owning workspace ID of the target resource for
// the current request/operation. When a shared-resource middleware or
// WithExecutionTenant has rebound the execution tenant, this returns the
// resource owner's workspace; otherwise it equals CallerTenantID(ctx).
func ResourceTenantID(ctx context.Context) uint64 {
	return types.MustTenantIDFromContext(ctx)
}

// CallerUserID returns the authenticated caller's user ID, or "" for non-user
// principals (such as API-key-only or background contexts).
func CallerUserID(ctx context.Context) string {
	if caller := types.CallerFromContext(ctx); caller.UserID != "" {
		return caller.UserID
	}
	userID, _ := types.UserIDFromContext(ctx)
	return userID
}
