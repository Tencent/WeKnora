package mcp

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestOAuthTokenTenant(t *testing.T) {
	builtin := &types.MCPService{ID: "builtin-dcr", TenantID: 0, IsBuiltin: true}
	local := &types.MCPService{ID: "svc", TenantID: 7}
	web := types.Principal{Type: types.PrincipalWebUser, ID: "42"}
	visitor := types.Principal{Type: types.PrincipalEmbedVisitor, ID: "7:visitor"}
	external := types.Principal{Type: types.PrincipalAPIExternalUser, ID: "7:user"}
	padded := types.Principal{Type: " " + types.PrincipalWebUser + " ", ID: "42"}

	for name, tc := range map[string]struct {
		svc    *types.MCPService
		caller uint64
		p      types.Principal
		want   uint64
	}{
		"built-in service, web user":          {builtin, 7, web, 0},
		"built-in service, embed visitor":     {builtin, 7, visitor, 7},
		"built-in service, external API user": {builtin, 7, external, 7},
		"workspace service, web user":         {local, 7, web, 7},
		"no service keeps the caller tenant":  {nil, 9, web, 9},
		"padded web principal is normalized":  {builtin, 7, padded, 0},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, tc.want, OAuthTokenTenant(tc.svc, tc.caller, tc.p))
		})
	}
}
