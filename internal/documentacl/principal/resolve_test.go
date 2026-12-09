package principal

import (
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
)

func TestResolveNativeCaller(t *testing.T) {
	binding := func(tenant int64, key uint64) (string, error) {
		if tenant == 7 && key == 42 {
			return "corp", nil
		}
		return "", errors.New("missing trusted namespace")
	}
	tests := []struct {
		name          string
		caller        NativeCaller
		kind          policy.SubjectType
		id, namespace string
		wantError     bool
	}{
		{"web", NativeCaller{TenantID: 7, Type: "web_user", ID: "user-1"}, policy.User, "user-1", "", false},
		{
			"tenant key",
			NativeCaller{TenantID: 7, Type: "api_tenant", ID: "7", APIKeyID: 42},
			policy.APIKey,
			"42",
			"",
			false,
		},
		{
			"platform key",
			NativeCaller{TenantID: 7, Type: "api_platform", ID: "42", APIKeyID: 42},
			policy.APIKey,
			"42",
			"",
			false,
		},
		{
			"external user via key",
			NativeCaller{TenantID: 7, Type: "api_external_user", ID: "7:alice", APIKeyID: 42},
			policy.ExternalUser,
			"alice",
			"corp",
			false,
		},
		{
			"mcp endpoint",
			NativeCaller{TenantID: 7, Type: "mcp_endpoint", ID: "7:endpoint-1"},
			policy.MCPEndpoint,
			"endpoint-1",
			"",
			false,
		},
		{
			"cross identity domain",
			NativeCaller{TenantID: 7, Type: "api_external_user", ID: "8:alice", APIKeyID: 42},
			"",
			"",
			"",
			true,
		},
		{"missing key", NativeCaller{TenantID: 7, Type: "api_external_user", ID: "7:alice"}, "", "", "", true},
		{
			"unknown namespace",
			NativeCaller{TenantID: 7, Type: "api_external_user", ID: "7:alice", APIKeyID: 99},
			"",
			"",
			"",
			true,
		},
		{"mcp wrong tenant", NativeCaller{TenantID: 7, Type: "mcp_endpoint", ID: "8:endpoint"}, "", "", "", true},
		{
			"unsupported embed",
			NativeCaller{TenantID: 7, Type: "embed_visitor", ID: "7:channel:visitor"},
			"",
			"",
			"",
			true,
		},
		{"user with key", NativeCaller{TenantID: 7, Type: "web_user", ID: "user", APIKeyID: 42}, "", "", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Resolve(tc.caller, binding)
			if tc.wantError {
				if err == nil {
					t.Fatalf("expected error: %#v", got)
				}
				return
			}
			if err != nil || got.Principal.TenantID != tc.caller.TenantID || got.Principal.Kind != tc.kind ||
				got.Principal.ID != tc.id ||
				got.Principal.Namespace != tc.namespace ||
				got.APIKeyID != tc.caller.APIKeyID {
				t.Fatalf("got %#v, %v", got, err)
			}
		})
	}
}
