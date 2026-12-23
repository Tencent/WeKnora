package native

import (
	"context"
	"net/http"
	"slices"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type (
	listScopeKey struct{}
	listScope    struct {
		tenant        uint64
		kb            string
		ids           []string
		authorization RetrievalAuthorization
		summaries     SummaryReader
	}
)

// ListGuard binds an ACL-filtered document scope before native list and count operations.
type ListGuard struct {
	authorization RetrievalAuthorization
	summaries     SummaryReader
}

// WithSummaries enables ACL status and management metadata for document lists.
func (g *ListGuard) WithSummaries(reader SummaryReader) *ListGuard {
	g.summaries = reader
	return g
}

// NewListGuard uses the same authorization as retrieval to scope lists.
func NewListGuard(authorization RetrievalAuthorization) *ListGuard {
	return &ListGuard{authorization: authorization}
}

// KnowledgeBase calculates scope after native KB access has been granted.
func (g *ListGuard) KnowledgeBase(param string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if g == nil || g.authorization == nil || c.Param(param) == "" {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
			return
		}
		tenant, ok := types.TenantIDFromContext(c.Request.Context())
		if !ok || tenant == 0 {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "document ACL unavailable"})
			return
		}
		kb := c.Param(param)
		ids, err := g.authorization.Scope(c.Request.Context(), kb)
		if err != nil {
			respondError(c, err)
			c.Abort()
			return
		}
		scope := listScope{
			tenant:        tenant,
			kb:            kb,
			ids:           slices.Clone(ids),
			authorization: g.authorization,
			summaries:     g.summaries,
		}
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), listScopeKey{}, scope))
		c.Next()
	}
}

func getListScope(ctx context.Context, tenant uint64, kb string) (listScope, error) {
	if ctx == nil {
		return listScope{}, ErrRetrievalUnavailable
	}
	scope, ok := ctx.Value(listScopeKey{}).(listScope)
	if !ok || scope.tenant != tenant || scope.kb != kb || scope.authorization == nil {
		return listScope{}, ErrRetrievalUnavailable
	}
	return scope, nil
}

// OptionalListScopeIDs preserves unscoped internal callers while rejecting a
// scope bound to a different tenant or knowledge base. HTTP callers must first
// require ListScopeIDs so an absent scope cannot expose a folder tree.
func OptionalListScopeIDs(ctx context.Context, tenant uint64, kb string) ([]string, bool, error) {
	if ctx == nil || ctx.Value(listScopeKey{}) == nil {
		return nil, false, nil
	}
	ids, err := ListScopeIDs(ctx, tenant, kb)
	return ids, true, err
}

// ListScopeIDs returns a copy of the authorized IDs bound to this tenant and knowledge base.
func ListScopeIDs(ctx context.Context, tenant uint64, kb string) ([]string, error) {
	scope, err := getListScope(ctx, tenant, kb)
	if err != nil {
		return nil, err
	}
	return slices.Clone(scope.ids), nil
}

// RecheckList fails the response if scope or any returned document changed
// while the page was being loaded. The caller must not emit partial results.
func RecheckList(ctx context.Context, tenant uint64, kb string, documents []*types.Knowledge) error {
	scope, err := getListScope(ctx, tenant, kb)
	if err != nil {
		return err
	}
	current, err := scope.authorization.Scope(ctx, kb)
	if err != nil {
		return err
	}
	expected := make(map[string]struct{}, len(scope.ids))
	for _, id := range scope.ids {
		if id == "" {
			return ErrRetrievalUnavailable
		}
		expected[id] = struct{}{}
	}
	observed := make(map[string]struct{}, len(current))
	for _, id := range current {
		if id == "" {
			return ErrRetrievalUnavailable
		}
		observed[id] = struct{}{}
	}
	if len(expected) != len(observed) {
		return ErrRetrievalUnavailable
	}
	for id := range expected {
		if _, ok := observed[id]; !ok {
			return ErrRetrievalUnavailable
		}
	}
	for _, doc := range documents {
		if doc == nil || doc.TenantID != tenant || doc.KnowledgeBaseID != kb {
			return ErrRetrievalUnavailable
		}
		if _, ok := expected[doc.ID]; !ok {
			return ErrRetrievalUnavailable
		}
		allowed, err := scope.authorization.Check(ctx, kb, doc.ID)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrRetrievalUnavailable
		}
	}
	return nil
}

// PageReader is the native service used by tool calls outside Gin.
type PageReader interface {
	ListPagedKnowledgeByKnowledgeBaseID(
		context.Context,
		string,
		*types.Pagination,
		types.KnowledgeListFilter,
	) (*types.PageResult, error)
}

// BindToolList scopes a tool call to the resource owner while preserving
// the authenticated caller. An empty set is still a scoped query.
func BindToolList(ctx context.Context, auth RetrievalAuthorization, kb string) (context.Context, []string, error) {
	if ctx == nil || auth == nil || kb == "" {
		return nil, nil, ErrRetrievalUnavailable
	}
	tenant, ok := types.TenantIDFromContext(ctx)
	if !ok || tenant == 0 {
		return nil, nil, ErrRetrievalUnavailable
	}
	ids, err := auth.Scope(ctx, kb)
	if err != nil {
		return nil, nil, ErrRetrievalUnavailable
	}
	scope := listScope{tenant: tenant, kb: kb, ids: slices.Clone(ids), authorization: auth}
	return context.WithValue(ctx, listScopeKey{}, scope), slices.Clone(ids), nil
}

// ListPage applies the server-derived scope before the native count and limit.
func ListPage(
	ctx context.Context,
	auth RetrievalAuthorization,
	reader PageReader,
	kb string,
	page *types.Pagination,
	filter types.KnowledgeListFilter,
) (*types.PageResult, error) {
	if reader == nil || page == nil || filter.ACLScoped {
		return nil, ErrRetrievalUnavailable
	}
	ctx, ids, err := BindToolList(ctx, auth, kb)
	if err != nil {
		return nil, err
	}
	tenant, _ := types.TenantIDFromContext(ctx)
	filter.ACLScoped, filter.ACLKnowledgeIDs = true, ids
	result, err := reader.ListPagedKnowledgeByKnowledgeBaseID(ctx, kb, page, filter)
	if err != nil || result == nil || result.Total < 0 || result.Total > int64(len(ids)) {
		return nil, ErrRetrievalUnavailable
	}
	rows, ok := result.Data.([]*types.Knowledge)
	if !ok || int64(len(rows)) > result.Total || RecheckList(ctx, tenant, kb, rows) != nil {
		return nil, ErrRetrievalUnavailable
	}
	return result, nil
}
