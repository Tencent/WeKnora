package access

import "context"

type portalWikiAuthorityKey struct{}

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
