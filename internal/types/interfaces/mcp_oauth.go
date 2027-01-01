package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// MCPOAuthRepository persists OAuth clients (per service) and tokens
// (per principal + service) for the MCP OAuth2 authorization-code flow.
type MCPOAuthRepository interface {
	// GetClient returns the registered OAuth client for a service, or
	// (nil, nil) when none has been registered yet.
	GetClient(ctx context.Context, tenantID uint64, serviceID string) (*types.MCPOAuthClient, error)

	// SaveClient creates or updates the registered OAuth client for a service.
	SaveClient(ctx context.Context, client *types.MCPOAuthClient) error

	// SaveClientIfAbsent stores client only when no client is registered for
	// (client.TenantID, client.ServiceID) yet, and returns the client stored
	// afterwards. inserted is false when another registration won a race, in
	// which case the returned client is that winner. One registration can be
	// shared by many users (builtin services keep it under the platform
	// tenant), so a concurrent first authorization must never replace it.
	SaveClientIfAbsent(
		ctx context.Context, client *types.MCPOAuthClient,
	) (stored *types.MCPOAuthClient, inserted bool, err error)

	// DeleteClient removes the registered OAuth client for a service.
	DeleteClient(ctx context.Context, tenantID uint64, serviceID string) error

	// DeleteClientIfMatches removes the registered OAuth client for a service
	// only while it is still clientID, so a runtime that holds an outdated
	// client cannot delete a newer registration other users already rely on.
	DeleteClientIfMatches(ctx context.Context, tenantID uint64, serviceID, clientID string) error

	// GetToken returns the stored token for (tenant, user, service), or
	// (nil, nil) when the user has not authorized yet.
	GetToken(ctx context.Context, tenantID uint64, userID, serviceID string) (*types.MCPOAuthToken, error)

	// GetTokenForPrincipal returns the stored token for (tenant, principal, service),
	// or (nil, nil) when the principal has not authorized yet.
	GetTokenForPrincipal(
		ctx context.Context, tenantID uint64, principal types.Principal, serviceID string,
	) (*types.MCPOAuthToken, error)

	// SaveToken creates or updates the per-user token for a service.
	SaveToken(ctx context.Context, token *types.MCPOAuthToken) error

	// SaveTokenForPrincipal creates or updates the per-principal token for a service.
	SaveTokenForPrincipal(ctx context.Context, token *types.MCPOAuthToken) error

	// DeleteToken removes the per-user token for a service (revoke /
	// re-authorize).
	DeleteToken(ctx context.Context, tenantID uint64, userID, serviceID string) error

	// DeleteTokenForPrincipal removes the per-principal token for a service.
	DeleteTokenForPrincipal(ctx context.Context, tenantID uint64, principal types.Principal, serviceID string) error

	// TryAcquireTokenRefreshLease atomically claims the right to use a refresh
	// token. This prevents concurrent instances from presenting the same
	// rotating refresh token to the authorization server.
	TryAcquireTokenRefreshLease(
		ctx context.Context,
		tenantID uint64,
		principal types.Principal,
		serviceID, leaseID string,
		leaseUntil time.Time,
	) (bool, error)

	// ReleaseTokenRefreshLease releases a lease only when leaseID still owns it.
	ReleaseTokenRefreshLease(
		ctx context.Context,
		tenantID uint64,
		principal types.Principal,
		serviceID, leaseID string,
	) error
}
