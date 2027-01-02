package personalplan

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestPersonalModelAdmission(t *testing.T) {
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "a")
	ctx = types.WithCaller(ctx, types.Caller{TenantID: 7, UserID: "a"})
	web := types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	if _, err := owner(web); err != nil {
		t.Fatal(err)
	}
	for _, other := range []context.Context{
		ctx, types.WithExecutionTenant(web, 9), types.WithPrincipalAuthSource(ctx, types.AuthSourceEmbed),
		types.WithPrincipalAuthSource(ctx, types.AuthSourceAPITenantKey),
		context.WithValue(web, types.UserIDContextKey, "b"),
	} {
		if _, err := owner(other); err == nil {
			t.Fatal("accepted a different principal or workspace")
		}
	}
	if _, _, err := Resolve(web, "plan-forged"); err == nil {
		t.Fatal("selection without explicit chat admission")
	}
}
