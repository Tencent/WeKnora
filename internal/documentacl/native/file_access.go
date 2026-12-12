package native

import (
	"context"
	"math"
	"slices"

	"github.com/Tencent/WeKnora/internal/documentacl/store"
)

// FileOriginReader resolves persisted document origins for a file reference.
type FileOriginReader interface {
	RecordedFileOrigins(context.Context, int64, string) (store.RecordedOrigins, error)
}

// TenantFileChecker checks access to a file reference in its owning tenant.
type TenantFileChecker interface {
	CheckTenantFile(context.Context, uint64, string) (bool, error)
}

// DocumentFileAccess checks a file against its recorded origins and current document permissions.
type DocumentFileAccess struct {
	documents KnowledgeReader
	origins   FileOriginReader
	content   ContentChecker
}

// NewDocumentFileAccess wires document lookup and file origin lookup into authorized file reads.
func NewDocumentFileAccess(
	documents KnowledgeReader,
	origins FileOriginReader,
	content ContentChecker,
) *DocumentFileAccess {
	return &DocumentFileAccess{documents: documents, origins: origins, content: content}
}

// Check permits a document-scoped file only when the exact document is a
// recorded origin, no known origin is unresolved, and every recorded origin
// permits the caller to read it. The caller must still enforce its
// native file operation and stream the exact checked reference.
func (a *DocumentFileAccess) Check(ctx context.Context, id, reference string) (bool, error) {
	if a == nil || a.documents == nil || a.origins == nil || a.content == nil || ctx == nil || id == "" ||
		reference == "" {
		return false, ErrRetrievalUnavailable
	}
	doc, err := a.documents.GetKnowledgeByIDOnly(ctx, id)
	if err != nil {
		return false, err
	}
	if doc == nil || doc.ID != id || doc.TenantID == 0 || doc.TenantID > math.MaxInt32 || doc.KnowledgeBaseID == "" ||
		doc.DeletedAt.Valid {
		return false, nil
	}
	allowed, err := a.content.Check(ctx, doc.KnowledgeBaseID, id)
	if err != nil || !allowed {
		return false, err
	}
	origins, err := a.origins.RecordedFileOrigins(ctx, int64(doc.TenantID), reference)
	if err != nil {
		return false, err
	}
	target := store.FileDocument{ID: doc.ID, KnowledgeBaseID: doc.KnowledgeBaseID}
	if origins.Unresolved || !slices.Contains(origins.Documents, target) {
		return false, nil
	}
	for _, origin := range origins.Documents {
		if origin == target {
			continue
		}
		allowed, err := a.content.Check(ctx, origin.KnowledgeBaseID, origin.ID)
		if err != nil || !allowed {
			return false, err
		}
	}
	return a.content.Check(ctx, doc.KnowledgeBaseID, id)
}

// CheckKnowledgeBase applies document ACLs to the stored object resolved by
// the native KB file proxy. Unknown legacy origins can only use the fallback
// when the resource-owning tenant has no document restrictions.
func (a *DocumentFileAccess) CheckKnowledgeBase(
	ctx context.Context,
	tenant uint64,
	kb, reference string,
) (bool, error) {
	if kb == "" {
		return false, ErrRetrievalUnavailable
	}
	return a.checkFileOrigins(ctx, tenant, kb, reference, false)
}

// CheckTenantFile verifies recorded document origins for the authenticated
// tenant proxy. The native route must still validate the locator and caller.
func (a *DocumentFileAccess) CheckTenantFile(ctx context.Context, tenant uint64, reference string) (bool, error) {
	return a.checkFileOrigins(ctx, tenant, "", reference, false)
}

// CheckInheritedFile permits anonymous access only to inherited documents.
// The route must first verify the native channel and live resource binding.
func (a *DocumentFileAccess) CheckInheritedFile(ctx context.Context, tenant uint64, reference string) (bool, error) {
	return a.checkFileOrigins(ctx, tenant, "", reference, true)
}

// CheckInheritedDocument adds the document ACL to an already authorized
// anonymous document read. tenant, kb and id must come from the native result.
func (a *DocumentFileAccess) CheckInheritedDocument(ctx context.Context, tenant uint64, kb, id string) (bool, error) {
	if a == nil || tenant == 0 || tenant > math.MaxInt32 {
		return false, ErrRetrievalUnavailable
	}
	check, ok := a.content.(interface {
		checkInherited(context.Context, int64, string, string) (bool, error)
	})
	if !ok {
		return false, ErrRetrievalUnavailable
	}
	return check.checkInherited(ctx, int64(tenant), kb, id)
}

func (a *DocumentFileAccess) checkFileOrigins(
	ctx context.Context,
	tenant uint64,
	kb, reference string,
	inheritedOnly bool,
) (bool, error) {
	if a == nil || a.origins == nil || a.content == nil || ctx == nil ||
		tenant == 0 || tenant > math.MaxInt32 || reference == "" {
		return false, ErrRetrievalUnavailable
	}
	origins, err := a.origins.RecordedFileOrigins(ctx, int64(tenant), reference)
	if err != nil {
		return false, err
	}
	if origins.Unresolved || len(origins.Documents) == 0 {
		scope := a.LegacyScope()
		if scope == nil {
			return false, ErrRetrievalUnavailable
		}
		return scope.LegacyFilesUnrestricted(ctx, int64(tenant))
	}
	if kb != "" && !slices.ContainsFunc(origins.Documents, func(doc store.FileDocument) bool {
		return doc.KnowledgeBaseID == kb
	}) {
		return false, nil
	}
	check := a.content.Check
	if inheritedOnly {
		check = func(ctx context.Context, kb, id string) (bool, error) {
			return a.CheckInheritedDocument(ctx, tenant, kb, id)
		}
	}
	for _, doc := range origins.Documents {
		allowed, err := check(ctx, doc.KnowledgeBaseID, doc.ID)
		if err != nil || !allowed {
			return false, err
		}
	}
	return true, nil
}
