package native

import (
	"context"

	"github.com/Tencent/WeKnora/internal/documentacl/retrieval"

	"github.com/Tencent/WeKnora/internal/documentacl/principal"
	"github.com/Tencent/WeKnora/internal/documentacl/service"
	"github.com/Tencent/WeKnora/internal/types"
)

// ResourceResolver must resolve the resource owner and native permission
// from server-loaded resources. Document must also verify that the document
// currently belongs to the stated knowledge base.
type ResourceResolver interface {
	KnowledgeBase(context.Context, string) (ownerTenant int64, allowed bool, err error)
	Document(context.Context, string, string) (ownerTenant int64, allowed bool, err error)
}

// ACLAccess provides the document decisions and list scope used by the native adapters.
type ACLAccess interface {
	BuildScope(context.Context, service.ScopeRequest) (service.Scope, error)
	CheckAccess(context.Context, service.Request) (bool, error)
}

type documentLocator interface {
	LocateDocument(context.Context, string) (string, error)
}

// RetrievalAccess combines native knowledge base permissions with the caller's document ACL.
type RetrievalAccess struct {
	native  ResourceResolver
	acl     ACLAccess
	binding principal.NamespaceBinding
}

// NewRetrievalAuthorization binds retrieval to the native resources, document policy and caller identity.
func NewRetrievalAuthorization(
	native ResourceResolver,
	acl ACLAccess,
	binding principal.NamespaceBinding,
) *RetrievalAccess {
	return &RetrievalAccess{native: native, acl: acl, binding: binding}
}

// ResolveKnowledgeBases returns native-authorized knowledge bases for the request.
func (a *RetrievalAccess) ResolveKnowledgeBases(ctx context.Context, ids []string) ([]string, error) {
	if a == nil || a.native == nil || len(ids) == 0 {
		return nil, ErrRetrievalUnavailable
	}
	locator, ok := a.native.(documentLocator)
	if !ok {
		return nil, ErrRetrievalUnavailable
	}
	if _, err := ResolveContext(ctx, a.binding); err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	var bases []string
	for _, id := range ids {
		kb, err := locator.LocateDocument(ctx, id)
		if err != nil {
			return nil, err
		}
		if err := authorizeRetrievalScope(ctx, kb); err != nil {
			return nil, err
		}
		if _, exists := seen[kb]; !exists {
			seen[kb] = struct{}{}
			bases = append(bases, kb)
		}
	}
	return bases, nil
}

// PostgresPredicate authorizes each knowledge base without enumerating its documents.
func (a *RetrievalAccess) PostgresPredicate(ctx context.Context, bases []string) (retrieval.PostgresPredicate, error) {
	if a == nil || a.native == nil || a.acl == nil || len(bases) == 0 {
		return retrieval.PostgresPredicate{}, ErrRetrievalUnavailable
	}
	caller, err := ResolveContext(ctx, a.binding)
	if err != nil {
		return retrieval.PostgresPredicate{}, err
	}
	targets := make([]retrieval.Target, 0, len(bases))
	for _, kb := range bases {
		if err := authorizeRetrievalScope(ctx, kb); err != nil {
			return retrieval.PostgresPredicate{}, err
		}
		owner, allowed, err := a.native.KnowledgeBase(ctx, kb)
		if err != nil {
			return retrieval.PostgresPredicate{}, err
		}
		if !allowed || owner <= 0 {
			return retrieval.PostgresPredicate{}, ErrRetrievalUnavailable
		}
		targets = append(targets, retrieval.Target{KnowledgeBaseID: kb, TenantID: owner})
	}
	return retrieval.NewPostgresPredicate(targets, caller.Principal)
}

// CheckUnrestrictedRetrieval authorizes a legacy engine only for a wholly
// inherited knowledge base. Document grants cannot enable this path.
func (a *RetrievalAccess) CheckUnrestrictedRetrieval(ctx context.Context, kb string) (bool, error) {
	if a == nil || a.native == nil || kb == "" {
		return false, ErrRetrievalUnavailable
	}
	policies, ok := a.acl.(DerivedPolicyReader)
	if !ok {
		return false, ErrRetrievalUnavailable
	}
	if err := authorizeRetrievalScope(ctx, kb); err != nil {
		return false, err
	}
	if _, err := ResolveContext(ctx, a.binding); err != nil {
		return false, err
	}
	owner, allowed, err := a.native.KnowledgeBase(ctx, kb)
	if err != nil || !allowed {
		return false, err
	}
	if owner <= 0 {
		return false, ErrRetrievalUnavailable
	}
	return policies.KnowledgeBaseUnrestrictedForTransfer(ctx, owner, kb)
}

// Scope returns the currently visible document IDs within one knowledge base.
func (a *RetrievalAccess) Scope(ctx context.Context, kb string) ([]string, error) {
	if a == nil || a.native == nil || a.acl == nil || kb == "" {
		return nil, ErrRetrievalUnavailable
	}
	if err := authorizeRetrievalScope(ctx, kb); err != nil {
		return nil, err
	}
	owner, allowed, err := a.native.KnowledgeBase(ctx, kb)
	if err != nil {
		return nil, err
	}
	if !allowed || owner <= 0 {
		return nil, ErrRetrievalUnavailable
	}
	caller, err := ResolveContext(ctx, a.binding)
	if err != nil {
		return nil, err
	}
	scope, err := a.acl.BuildScope(
		ctx,
		service.ScopeRequest{TenantID: owner, KnowledgeBaseID: kb, NativeAllowed: true, Principal: caller.Principal},
	)
	if err != nil {
		return nil, err
	}
	return scope.KnowledgeIDs, nil
}

// Check rechecks the caller's permission for one retrieved document.
func (a *RetrievalAccess) Check(ctx context.Context, kb, id string) (bool, error) {
	if a == nil || a.native == nil || a.acl == nil || kb == "" || id == "" {
		return false, ErrRetrievalUnavailable
	}
	if err := authorizeRetrievalScope(ctx, kb); err != nil {
		return false, err
	}
	owner, allowed, err := a.native.Document(ctx, kb, id)
	if err != nil {
		return false, err
	}
	if !allowed {
		return false, nil
	}
	if owner <= 0 {
		return false, ErrRetrievalUnavailable
	}
	caller, err := ResolveContext(ctx, a.binding)
	if err != nil {
		return false, err
	}
	return a.acl.CheckAccess(
		ctx,
		service.Request{
			TenantID:        owner,
			KnowledgeID:     id,
			KnowledgeBaseID: kb,
			NativeAllowed:   true,
			Principal:       caller.Principal,
		},
	)
}

func authorizeRetrievalScope(ctx context.Context, kb string) error {
	if scope, ok := types.TenantAPIKeyScopeFromContext(ctx); ok && !scope.FullAccess &&
		!scope.HasCapability(types.APIKeyCapabilityRetrieve) {
		return ErrRetrievalUnavailable
	}
	return types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kb)
}

// recheckDocuments revalidates native KB permission after recall and then
// evaluates current document state. Only ResourceAccess delegates document
// membership checks to the batch store, which binds each document to the KB.
func (a *RetrievalAccess) recheckDocuments(ctx context.Context, kb string, ids []string) (map[string]bool, error) {
	batch, supportsBatch := a.acl.(interface {
		CheckDocuments(context.Context, service.ScopeRequest, []string) (service.Scope, error)
	})
	_, standardNativeAccess := a.native.(*ResourceAccess)
	if !supportsBatch || !standardNativeAccess {
		return recheckIndividually(ctx, a, kb, ids)
	}
	if err := authorizeRetrievalScope(ctx, kb); err != nil {
		return nil, err
	}
	owner, allowed, err := a.native.KnowledgeBase(ctx, kb)
	if err != nil || !allowed {
		return nil, err
	}
	if owner <= 0 {
		return nil, ErrRetrievalUnavailable
	}
	caller, err := ResolveContext(ctx, a.binding)
	if err != nil {
		return nil, err
	}
	scope, err := batch.CheckDocuments(ctx, service.ScopeRequest{
		TenantID: owner, KnowledgeBaseID: kb, NativeAllowed: true, Principal: caller.Principal,
	}, ids)
	if err != nil {
		return nil, err
	}
	result := make(map[string]bool, len(scope.KnowledgeIDs))
	for _, id := range scope.KnowledgeIDs {
		result[id] = true
	}
	return result, nil
}
