package native

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

type fakeKnowledgeReader struct{ doc *types.Knowledge }

func (r fakeKnowledgeReader) GetKnowledgeByIDOnly(context.Context, string) (*types.Knowledge, error) {
	return r.doc, nil
}

type fakeKBReader struct{ kb *types.KnowledgeBase }

func (r fakeKBReader) GetKnowledgeBaseByIDOnly(context.Context, string) (*types.KnowledgeBase, error) {
	return r.kb, nil
}

type fakeShares struct{ granted bool }

func (s fakeShares) CheckTenantKBPermission(
	context.Context,
	string,
	uint64,
	types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	return types.OrgRoleViewer, s.granted, nil
}

func TestNativeResourcesCheckOwnerSharingAndDocumentBinding(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = types.WithCaller(ctx, types.Caller{TenantID: 7, UserID: "alice", Role: types.TenantRoleViewer})
	kb := &types.KnowledgeBase{ID: "kb", TenantID: 9}
	doc := &types.Knowledge{ID: "doc", TenantID: 9, KnowledgeBaseID: "kb"}
	access := NewResourceAccess(fakeKBReader{kb}, fakeKnowledgeReader{doc}, fakeShares{granted: true})
	owner, allowed, err := access.Document(ctx, "kb", "doc")
	if err != nil || !allowed || owner != 9 {
		t.Fatalf("shared document: %d %v %v", owner, allowed, err)
	}
	doc.KnowledgeBaseID = "another"
	_, allowed, err = access.Document(ctx, "kb", "doc")
	if err != nil || allowed {
		t.Fatalf("wrong KB: %v %v", allowed, err)
	}
	doc.KnowledgeBaseID = "kb"
	doc.DeletedAt.Valid = true
	_, allowed, err = access.Document(ctx, "kb", "doc")
	if err != nil || allowed {
		t.Fatalf("deleted document: %v %v", allowed, err)
	}
	doc.DeletedAt.Valid = false
	denied := NewResourceAccess(fakeKBReader{kb}, fakeKnowledgeReader{doc}, fakeShares{})
	_, allowed, err = denied.KnowledgeBase(ctx, "kb")
	if err != nil || allowed {
		t.Fatalf("unshared KB: %v %v", allowed, err)
	}
}
