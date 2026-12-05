package mcp

import "github.com/Tencent/WeKnora/internal/types"

// OAuthTokenTenant returns the tenant under which OAuth tokens and the
// dynamically registered OAuth client of svc are stored for principal p.
//
// A built-in service is one row shared by every workspace, so an interactive
// web user's token (and the one client registration all users share) is kept
// under the service's own platform tenant: one authorization then works in
// every workspace, including runs of an agent shared from another workspace.
// Web user IDs are global, so this cannot mix two users. Every other
// principal type (IM, embed, API callers, MCP endpoints) and every service
// that is not built in keeps callerTenant, exactly as before.
func OAuthTokenTenant(svc *types.MCPService, callerTenant uint64, p types.Principal) uint64 {
	if svc != nil && svc.IsBuiltin && p.Normalize().Type == types.PrincipalWebUser {
		return svc.TenantID
	}
	return callerTenant
}
