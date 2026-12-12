package native

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/service"
	"github.com/Tencent/WeKnora/internal/types"
)

type fakeNativeAccess struct{ allow bool }

func (a fakeNativeAccess) KnowledgeBase(_ context.Context, _ string) (int64, bool, error) {
	return 9, a.allow, nil
}

func (a fakeNativeAccess) Document(_ context.Context, _, _ string) (int64, bool, error) {
	return 9, a.allow, nil
}

type fakeACLService struct {
	lastScope   service.ScopeRequest
	lastRequest service.Request
}

func (a *fakeACLService) BuildScope(_ context.Context, r service.ScopeRequest) (service.Scope, error) {
	a.lastScope = r
	return service.Scope{KnowledgeIDs: []string{"doc"}}, nil
}

func (a *fakeACLService) CheckAccess(_ context.Context, r service.Request) (bool, error) {
	a.lastRequest = r
	return true, nil
}

func TestNativeRetrievalAuthorization(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalAPIExternalUser, ID: "7:alice"})
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceAPISignedToken)
	ctx = types.WithTenantAPIKeyScope(
		ctx,
		types.TenantAPIKeyScope{
			KeyID:            42,
			KnowledgeBaseIDs: types.StringArray{"kb"},
			Capabilities:     types.StringArray{string(types.APIKeyCapabilityRetrieve)},
		},
	)
	ctx = types.WithExecutionTenant(ctx, 9)
	acl := &fakeACLService{}
	a := NewRetrievalAuthorization(
		fakeNativeAccess{allow: true},
		acl,
		func(int64, uint64) (string, error) { return "corp", nil },
	)
	ids, err := a.Scope(ctx, "kb")
	if err != nil || len(ids) != 1 || acl.lastScope.TenantID != 9 || acl.lastScope.Principal.TenantID != 7 ||
		acl.lastScope.Principal.Kind != policy.ExternalUser {
		t.Fatalf("scope: %#v %#v %v", ids, acl.lastScope, err)
	}
	allowed, err := a.Check(ctx, "kb", "doc")
	if err != nil || !allowed || acl.lastRequest.TenantID != 9 || acl.lastRequest.KnowledgeID != "doc" {
		t.Fatalf("check: %v %#v %v", allowed, acl.lastRequest, err)
	}
	if _, err := a.Scope(ctx, "not-in-key-scope"); err == nil {
		t.Fatal("native key scope not enforced")
	}
	withoutCapability := types.WithTenantAPIKeyScope(
		ctx,
		types.TenantAPIKeyScope{KeyID: 42, KnowledgeBaseIDs: types.StringArray{"kb"}},
	)
	if _, err := a.Scope(withoutCapability, "kb"); err == nil {
		t.Fatal("missing retrieve capability accepted")
	}
	denied := NewRetrievalAuthorization(
		fakeNativeAccess{},
		acl,
		func(int64, uint64) (string, error) { return "corp", nil },
	)
	if _, err := denied.Scope(ctx, "kb"); err == nil {
		t.Fatal("native KB denial ignored")
	}
	if allowed, err := denied.Check(ctx, "kb", "doc"); err != nil || allowed {
		t.Fatalf("native doc denial: %v %v", allowed, err)
	}
}
