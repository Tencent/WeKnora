package native

import (
	"context"
	"errors"
	"testing"

	aclservice "github.com/Tencent/WeKnora/internal/documentacl/service"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
	"github.com/Tencent/WeKnora/internal/types"
)

type fakeCreatorReader struct {
	id  string
	err error
}

func (f fakeCreatorReader) Creator(context.Context, int64, string) (string, error) {
	return f.id, f.err
}

func managementContext(user string, role types.TenantRole) context.Context {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.UserIDContextKey, user)
	ctx = types.WithCaller(ctx, types.Caller{TenantID: 1, UserID: user, Role: role})
	ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: user})
	return types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
}

func TestManagementGateRequiresNativeRightsAndDocumentOwnership(t *testing.T) {
	kb := &types.KnowledgeBase{ID: "kb", TenantID: 1, CreatorID: "alice"}
	doc := &types.Knowledge{ID: "doc", TenantID: 1, KnowledgeBaseID: "kb"}
	gate := NewManagementGate(fakeKBReader{kb}, fakeKnowledgeReader{doc}, nil, fakeCreatorReader{id: "alice"})
	ctx := managementContext("alice", types.TenantRoleContributor)
	if actor, err := gate.Authorize(ctx, 1, "kb", "doc"); err != nil || actor != "alice" {
		t.Fatalf("creator: %q %v", actor, err)
	}
	noCreator := NewManagementGate(
		fakeKBReader{kb},
		fakeKnowledgeReader{doc},
		nil,
		fakeCreatorReader{err: store.ErrNotFound},
	)
	if _, err := noCreator.Authorize(ctx, 1, "kb", "doc"); !errors.Is(err, aclservice.ErrManagementDenied) {
		t.Fatalf("legacy creator: %v", err)
	}
	kb.CreatorID = "someone-else"
	if _, err := gate.Authorize(ctx, 1, "kb", "doc"); !errors.Is(err, aclservice.ErrManagementDenied) {
		t.Fatalf("native ownership: %v", err)
	}
	admin := managementContext("admin", types.TenantRoleAdmin)
	if actor, err := gate.Authorize(admin, 1, "kb", "doc"); err != nil || actor != "admin" {
		t.Fatalf("admin: %q %v", actor, err)
	}
	doc.KnowledgeBaseID = "other"
	if _, err := gate.Authorize(admin, 1, "kb", "doc"); !errors.Is(err, aclservice.ErrManagementDenied) {
		t.Fatalf("wrong KB: %v", err)
	}
	doc.KnowledgeBaseID = "kb"
	machine := types.WithTenantAPIKeyScope(admin, types.TenantAPIKeyScope{KeyID: 42})
	if _, err := gate.Authorize(machine, 1, "kb", "doc"); !errors.Is(err, aclservice.ErrManagementDenied) {
		t.Fatalf("machine management: %v", err)
	}
}
