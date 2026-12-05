package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAgentUseAccessValidatesPrincipalsAndHidesTheAllowlist(t *testing.T) {
	for _, policy := range []AgentUseAccess{
		{},
		{Mode: "unknown"},
		{Mode: "restricted", UserIDs: []string{"arbitrary-principal"}},
		{Mode: "workspace", Roles: []TenantRole{TenantRoleViewer}},
		{Mode: "restricted", Roles: []TenantRole{"group"}},
	} {
		require.Error(t, policy.Validate())
	}
	require.NoError(t, (AgentUseAccess{Mode: "workspace"}).Validate())
	require.NoError(t, (AgentUseAccess{Mode: "restricted"}).Validate())
	agent := CustomAgent{UseAccess: &AgentUseAccess{Mode: "restricted", UserIDs: []string{"secret"}}}
	encoded, err := json.Marshal(agent)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "secret")
}
