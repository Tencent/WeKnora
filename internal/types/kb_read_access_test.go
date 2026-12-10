package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestKBReadAccessValidation(t *testing.T) {
	for _, p := range []KBReadAccess{
		{},
		{Mode: "public"},
		{Mode: "restricted", UserIDs: []string{"not-a-user"}},
		{Mode: "workspace", Roles: []TenantRole{TenantRoleViewer}},
		{Mode: "restricted", Roles: []TenantRole{"group"}},
	} {
		require.Error(t, p.Validate())
	}
	require.NoError(t, (KBReadAccess{Mode: "workspace"}).Validate())
	require.NoError(t, (KBReadAccess{Mode: "restricted"}).Validate())
	kb := KnowledgeBase{ReadAccess: &KBReadAccess{Mode: "restricted", UserIDs: []string{"secret-user"}}}
	encoded, err := json.Marshal(kb)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "secret-user")
}
