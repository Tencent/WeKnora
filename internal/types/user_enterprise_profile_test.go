package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEnterpriseProfilePatch(t *testing.T) {
	patch := EnterpriseProfilePatch(map[string]interface{}{"attributes": map[string]interface{}{
		"XM": "name-A", "RJXM": "name-B", "SZDW": "raw-unit", "SZDWCODE": "001-A",
		"TEL": "private", "XB": "private",
		"RJGH": "identity", "RJEMAIL": "identity",
		"POSITION": nil, "STAFFTYPE": "", "HEADCOUNTTYPE": 42,
	}})
	require.Equal(
		t,
		map[string]string{
			"xm_name":       "name-A",
			"real_name":     "name-A",
			"rj_name":       "name-B",
			"org_unit_id":   "raw-unit",
			"org_unit_code": "001-A",
		},
		patch,
	)
	require.Empty(t, EnterpriseProfilePatch(nil))
	require.Empty(t, EnterpriseProfilePatch(map[string]interface{}{"attributes": []string{"bad"}}))
}
