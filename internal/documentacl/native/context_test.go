package native

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestNativePrincipalAcrossResourceTenantSwitch(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalAPIExternalUser, ID: "7:alice"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceAPISignedToken)
	ctx = types.WithTenantAPIKeyScope(
		ctx,
		types.TenantAPIKeyScope{KeyID: 42, KnowledgeBaseIDs: types.StringArray{"shared-kb"}},
	)
	ctx = types.WithExecutionTenant(ctx, 9)
	got, err := ResolveContext(ctx, func(tenant int64, key uint64) (string, error) {
		if tenant == 7 && key == 42 {
			return "corp", nil
		}
		return "", errors.New("unbound")
	})
	if err != nil || got.Principal.TenantID != 7 || got.Principal.Kind != policy.ExternalUser ||
		got.Principal.ID != "alice" ||
		got.Principal.Namespace != "corp" ||
		got.APIKeyID != 42 {
		t.Fatalf("resolved: %#v, %v", got, err)
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, "shared-kb"); err != nil {
		t.Fatal(err)
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, "other-kb"); err == nil {
		t.Fatal("native key scope was lost")
	}
}

func TestNativePrincipalRejectsMissingAndConflictingContext(t *testing.T) {
	if _, err := ResolveContext(context.Background(), nil); err == nil {
		t.Fatal("missing caller accepted")
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "alice"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	ctx = types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{KeyID: 42})
	if _, err := ResolveContext(ctx, nil); err == nil {
		t.Fatal("web principal with machine scope accepted")
	}
	ctx = context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalMCPEndpoint, ID: "7:ep"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceMCPEndpoint)
	ctx = types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{})
	got, err := ResolveContext(ctx, nil)
	if err != nil || got.Principal.Kind != policy.MCPEndpoint || got.Principal.ID != "ep" {
		t.Fatalf("MCP: %#v, %v", got, err)
	}
}

func TestNativePrincipalIMInheritsWithoutDocumentGrants(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalIMUser, ID: "7:channel:wecom:sender"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceIM)
	resolved, err := ResolveContext(ctx, nil)
	if err != nil || resolved.Principal.Kind != policy.IMUser {
		t.Fatalf("IM principal: %#v, %v", resolved, err)
	}
	now := time.Now()
	if !policy.Allowed(true, 7, false, nil, resolved.Principal, now) ||
		policy.Allowed(false, 7, false, nil, resolved.Principal, now) {
		t.Fatal("IM document access must inherit the native knowledge-base decision")
	}
	restricted := &policy.Policy{
		Mode: policy.Restricted, Status: policy.Active,
		Grants: []policy.Subject{{Type: policy.IMUser, ID: resolved.Principal.ID}},
	}
	if policy.Allowed(true, 7, true, restricted, resolved.Principal, now) {
		t.Fatal("unbound IM principal was allowed to read a restricted document")
	}
	if _, err := ResolveContext(types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb), nil); err == nil {
		t.Fatal("IM identity without the native IM authentication source was accepted")
	}
}
