package access

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestCallerAndResourceTenantIDStayDistinctAcrossExecutionRebind(t *testing.T) {
	ctx := context.Background()
	ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(10))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "user-1")
	ctx = types.WithCaller(ctx, types.Caller{
		TenantID: 10,
		UserID:   "user-1",
		Role:     types.TenantRoleContributor,
	})

	// Before rebinding, caller and resource tenant match.
	if got := CallerTenantID(ctx); got != 10 {
		t.Fatalf("CallerTenantID = %d, want 10", got)
	}
	if got := ResourceTenantID(ctx); got != 10 {
		t.Fatalf("ResourceTenantID = %d, want 10", got)
	}

	// After shared-KB execution rebind to owner workspace 42:
	// CallerTenantID stays 10, ResourceTenantID becomes 42.
	sharedCtx := types.WithExecutionTenant(ctx, 42)
	if got := CallerTenantID(sharedCtx); got != 10 {
		t.Fatalf("CallerTenantID after rebind = %d, want 10", got)
	}
	if got := ResourceTenantID(sharedCtx); got != 42 {
		t.Fatalf("ResourceTenantID after rebind = %d, want 42", got)
	}
	if got := CallerUserID(sharedCtx); got != "user-1" {
		t.Fatalf("CallerUserID = %q, want user-1", got)
	}
}
