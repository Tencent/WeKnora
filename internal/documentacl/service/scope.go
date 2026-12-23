package service

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
)

// ScopeRequest identifies the native scope and caller for document enumeration.
type ScopeRequest struct {
	TenantID        int64
	KnowledgeBaseID string
	NativeAllowed   bool
	Principal       policy.Principal
}

// Scope is always an explicit allowlist. A zero value allows no documents.
// It is a snapshot, not a substitute for rechecking results after retrieval.
type Scope struct{ KnowledgeIDs []string }

type scopeRepository interface {
	ListForKnowledgeBase(context.Context, int64, string) ([]store.DocumentState, error)
}

// BuildScope requires independently verified native knowledge-base access. The
// caller must apply the allowlist before any ranking or result limit and must
// recheck access when returning or using each document.
func (a *Authorizer) BuildScope(ctx context.Context, request ScopeRequest) (Scope, error) {
	return a.checkScope(ctx, request, nil)
}

// CheckDocuments reevaluates only the recalled documents. An empty subset
// grants nothing. The caller must freshly verify native KB access.
func (a *Authorizer) CheckDocuments(ctx context.Context, request ScopeRequest, ids []string) (Scope, error) {
	if len(ids) == 0 {
		return Scope{}, nil
	}
	return a.checkScope(ctx, request, ids)
}

func (a *Authorizer) checkScope(ctx context.Context, request ScopeRequest, ids []string) (Scope, error) {
	if !request.NativeAllowed {
		return Scope{}, nil
	}
	if a == nil || a.repository == nil || a.now == nil || request.TenantID <= 0 || request.Principal.TenantID <= 0 ||
		strings.TrimSpace(request.KnowledgeBaseID) == "" {
		return Scope{}, ErrInvalidRequest
	}
	now := a.now()
	if now.IsZero() {
		return Scope{}, ErrInvalidRequest
	}
	var documents []store.DocumentState
	var err error
	if len(ids) > 0 {
		repository, ok := a.repository.(interface {
			ListByKnowledgeIDs(context.Context, int64, string, []string) ([]store.DocumentState, error)
		})
		if !ok {
			return Scope{}, ErrInvalidRequest
		}
		documents, err = repository.ListByKnowledgeIDs(ctx, request.TenantID, request.KnowledgeBaseID, ids)
	} else {
		repository, ok := a.repository.(interface {
			ListForReadScope(context.Context, int64, string) ([]store.DocumentState, error)
		})
		if !ok {
			return Scope{}, ErrInvalidRequest
		}
		documents, err = repository.ListForReadScope(ctx, request.TenantID, request.KnowledgeBaseID)
	}
	if err != nil {
		return Scope{}, err
	}
	check := a.readDecision(ctx, request.TenantID, request.Principal, now)
	var scope Scope
	for _, doc := range documents {
		allowed, err := check(doc.State)
		if err != nil {
			return Scope{}, err
		}
		if allowed {
			scope.KnowledgeIDs = append(scope.KnowledgeIDs, doc.KnowledgeID)
		}
	}
	return scope, nil
}
