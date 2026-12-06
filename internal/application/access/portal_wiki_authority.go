package access

import (
	"context"
	"reflect"

	"github.com/Tencent/WeKnora/internal/types"
)

type (
	portalWikiAuthorityKey struct{}
	portalWikiBoundaryKey  struct{}
)

type portalWikiBoundary struct {
	target *PortalKBTarget
	tenant uint64
	kb     string
}

// BeginPortalWikiRead checks live authority before acquiring a page transaction.
// Its completion check must run after releasing that transaction, including on
// single-connection databases. Generated-only callers need no manual authority.
func BeginPortalWikiRead(ctx context.Context, tenant uint64, kb string) (context.Context, func() error, error) {
	target, present := ctx.Value(portalWikiAuthorityKey{}).(*PortalKBTarget)
	if !present {
		return ctx, func() error { return nil }, nil
	}
	fresh := WithoutPortalSnapshotReads(ctx)
	if err := CheckPortalWikiAuthority(fresh, tenant, kb); err != nil {
		return nil, nil, err
	}
	boundary := portalWikiBoundary{target: target, tenant: tenant, kb: kb}
	return context.WithValue(ctx, portalWikiBoundaryKey{}, boundary), func() error {
		return CheckPortalWikiAuthority(fresh, tenant, kb)
	}, nil
}

// CheckPortalWikiReadBinding performs no I/O while a page transaction owns the
// connection. Only BeginPortalWikiRead can issue this request-local boundary.
func CheckPortalWikiReadBinding(ctx context.Context, tenant uint64, kb string) error {
	boundary, ok := ctx.Value(portalWikiBoundaryKey{}).(portalWikiBoundary)
	target, present := ctx.Value(portalWikiAuthorityKey{}).(*PortalKBTarget)
	if !ok || !present || target == nil || boundary.target != target ||
		boundary.tenant != tenant || boundary.kb != kb ||
		target.descriptor.TenantID != tenant || target.descriptor.ID != kb {
		return ErrForbidden
	}
	principal, ok := ctx.Value(types.PrincipalContextKey).(types.Principal)
	if !ok || principal != target.principal || !reflect.DeepEqual(types.CallerFromContext(ctx), target.caller) ||
		!reflect.DeepEqual(normalizedReadCredential(ctx), target.credential) {
		return ErrUnauthorized
	}
	return nil
}

// PortalWikiContext carries only a server-resolved target. It does not grant
// authority from document IDs, request headers or a persisted page seal.
func PortalWikiContext(ctx context.Context, target *PortalKBTarget) (context.Context, error) {
	if err := target.Revalidate(ctx); err != nil {
		return nil, err
	}
	return context.WithValue(ctx, portalWikiAuthorityKey{}, target), nil
}

// CheckPortalWikiAuthority reuses the current whole-KB public/private policy,
// key scope, membership and share checks at every manual-page output boundary.
func CheckPortalWikiAuthority(ctx context.Context, tenant uint64, kb string) error {
	target, ok := ctx.Value(portalWikiAuthorityKey{}).(*PortalKBTarget)
	if !ok || target == nil || target.descriptor.TenantID != tenant || target.descriptor.ID != kb {
		return ErrForbidden
	}
	return target.Revalidate(ctx)
}
