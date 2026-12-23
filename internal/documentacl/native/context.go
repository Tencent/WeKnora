// Package native adapts the authenticated WeKnora context to extension types.
package native

import (
	"context"
	"math"

	"github.com/Tencent/WeKnora/internal/documentacl/principal"
	"github.com/Tencent/WeKnora/internal/types"
)

// ResolveContext only translates authenticated caller identity. Callers must
// separately enforce native resource authorization and machine scope. A
// trusted namespace binding is required for an external API user.
func ResolveContext(ctx context.Context, binding principal.NamespaceBinding) (principal.Resolved, error) {
	if ctx == nil {
		return principal.Resolved{}, principal.ErrUnsupportedCaller
	}
	caller := types.CallerFromContext(ctx)
	p, ok := types.PrincipalFromContext(ctx)
	if !ok || caller.TenantID == 0 || caller.TenantID > math.MaxInt32 {
		return principal.Resolved{}, principal.ErrUnsupportedCaller
	}
	source := types.PrincipalAuthSourceFromContext(ctx)
	scope, hasScope := types.TenantAPIKeyScopeFromContext(ctx)
	switch p.Type {
	case types.PrincipalWebUser:
		if source != types.AuthSourceWeb || hasScope {
			return principal.Resolved{}, principal.ErrUnsupportedCaller
		}
	case types.PrincipalAPITenant:
		if source != types.AuthSourceAPITenantKey || !hasScope || scope.KeyID == 0 {
			return principal.Resolved{}, principal.ErrUnsupportedCaller
		}
	case types.PrincipalAPIPlatform:
		if source != types.AuthSourceAPIPlatformKey || !hasScope || scope.KeyID == 0 {
			return principal.Resolved{}, principal.ErrUnsupportedCaller
		}
	case types.PrincipalAPIExternalUser:
		if (source != types.AuthSourceAPIDirectHeader && source != types.AuthSourceAPISignedToken) || !hasScope ||
			scope.KeyID == 0 {
			return principal.Resolved{}, principal.ErrUnsupportedCaller
		}
	case types.PrincipalMCPEndpoint:
		if source != types.AuthSourceMCPEndpoint || !hasScope || scope.KeyID != 0 {
			return principal.Resolved{}, principal.ErrUnsupportedCaller
		}
	case types.PrincipalIMUser:
		if source != types.AuthSourceIM || hasScope {
			return principal.Resolved{}, principal.ErrUnsupportedCaller
		}
	case types.PrincipalEmbedChannel, types.PrincipalEmbedSession, types.PrincipalEmbedUser:
		// Embed validates its channel and session before starting the detached
		// QA turn, which carries the verified principal and auth source.
		if source != types.AuthSourceEmbed || hasScope {
			return principal.Resolved{}, principal.ErrUnsupportedCaller
		}
	default:
		return principal.Resolved{}, principal.ErrUnsupportedCaller
	}
	return principal.Resolve(
		principal.NativeCaller{TenantID: int64(caller.TenantID), Type: p.Type, ID: p.ID, APIKeyID: scope.KeyID},
		binding,
	)
}
