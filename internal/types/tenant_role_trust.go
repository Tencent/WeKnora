package types

import "context"

// TenantRoleIsTrusted rejects HTTP authentication's compatibility-only role.
// Internal callers that already supply a verified Caller need no extra marker.
func TenantRoleIsTrusted(ctx context.Context) bool {
	trusted, marked := ctx.Value(TenantRoleTrustedContextKey).(bool)
	return !marked || trusted
}
