package native

import (
	"context"
	"math"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
)

// KnowledgeBaseReader resolves the native knowledge base and its owner.
type KnowledgeBaseReader interface {
	GetKnowledgeBaseByIDOnly(context.Context, string) (*types.KnowledgeBase, error)
}

// KnowledgeReader resolves the native document and its resource bindings.
type KnowledgeReader interface {
	GetKnowledgeByIDOnly(context.Context, string) (*types.Knowledge, error)
}

// ResourceAccess checks the native permissions and ownership that document ACLs build on.
type ResourceAccess struct {
	bases     KnowledgeBaseReader
	documents KnowledgeReader
	shares    access.KBShareLookup
}

// NewResourceAccess connects the ACL adapter to the native resource readers and sharing rules.
func NewResourceAccess(
	bases KnowledgeBaseReader,
	documents KnowledgeReader,
	shares access.KBShareLookup,
) *ResourceAccess {
	return &ResourceAccess{bases: bases, documents: documents, shares: shares}
}

// KnowledgeBase resolves ownership and checks native knowledge base access.
func (r *ResourceAccess) KnowledgeBase(ctx context.Context, id string) (int64, bool, error) {
	if r == nil || r.bases == nil || id == "" {
		return 0, false, ErrRetrievalUnavailable
	}
	kb, err := r.bases.GetKnowledgeBaseByIDOnly(ctx, id)
	if err != nil {
		return 0, false, err
	}
	if kb == nil || kb.ID != id || kb.TenantID == 0 || kb.TenantID > math.MaxInt32 || kb.DeletedAt.Valid {
		return 0, false, nil
	}
	// Server-managed temporary indexes can contain private derived passages.
	// Only their owning services may read candidates through native retrieval.
	if kb.IsTemporary && ctx.Value(systemIndexKey{}) != id {
		return 0, false, nil
	}
	allowed, err := access.NewKBPermissions(ctx, r.shares).Check(id, kb.TenantID, types.OrgRoleViewer)
	if err != nil {
		return 0, false, err
	}
	return int64(kb.TenantID), allowed, nil
}

// Document checks document ownership and native access in the specified knowledge base.
func (r *ResourceAccess) Document(ctx context.Context, kbID, id string) (int64, bool, error) {
	if r == nil || r.documents == nil || id == "" {
		return 0, false, ErrRetrievalUnavailable
	}
	owner, allowed, err := r.KnowledgeBase(ctx, kbID)
	if err != nil || !allowed {
		return owner, false, err
	}
	doc, err := r.documents.GetKnowledgeByIDOnly(ctx, id)
	if err != nil {
		return 0, false, err
	}
	if doc == nil || doc.ID != id || doc.KnowledgeBaseID != kbID || doc.TenantID != uint64(owner) ||
		doc.DeletedAt.Valid {
		return 0, false, nil
	}
	return owner, true, nil
}

// LocateDocument resolves a document-only target using server-loaded data and
// verifies native read access before returning its owning knowledge base.
func (r *ResourceAccess) LocateDocument(ctx context.Context, id string) (string, error) {
	if r == nil || r.documents == nil || id == "" {
		return "", ErrRetrievalUnavailable
	}
	doc, err := r.documents.GetKnowledgeByIDOnly(ctx, id)
	if err != nil {
		return "", err
	}
	if doc == nil || doc.ID != id || doc.DeletedAt.Valid || doc.KnowledgeBaseID == "" {
		return "", ErrRetrievalUnavailable
	}
	_, allowed, err := r.Document(ctx, doc.KnowledgeBaseID, id)
	if err != nil {
		return "", err
	}
	if !allowed {
		return "", ErrRetrievalUnavailable
	}
	return doc.KnowledgeBaseID, nil
}

type systemIndexKey struct{}

// WithSystemIndex allows native retrieval from one validated server-managed
// index. Its caller remains responsible for authorizing the derived content.
func WithSystemIndex(ctx context.Context, knowledgeBaseID string) context.Context {
	return context.WithValue(ctx, systemIndexKey{}, knowledgeBaseID)
}
