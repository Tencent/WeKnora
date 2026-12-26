package datasource

import (
	"strings"
	"testing"
)

func TestSharePointAvailability(t *testing.T) {
	key := strings.Repeat("a", 32)
	cases := []struct {
		name                  string
		aesKey, enabled, list string
		tenant                uint64
		want                  bool
	}{
		{name: "available by default", aesKey: key, tenant: 10000, want: true},
		{name: "disabled", aesKey: key, tenant: 10000, enabled: "off"},
		{name: "disabled by zero", aesKey: key, tenant: 10000, enabled: "0"},
		{name: "denied", aesKey: key, tenant: 10000, list: "42"},
		{name: "allowed", aesKey: key, tenant: 10000, list: "42, 10000", want: true},
		{name: "missing aes key disables", aesKey: "", tenant: 10000, want: false},
		{name: "zero tenant disables", aesKey: key, tenant: 0, want: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("SYSTEM_AES_KEY", c.aesKey)
			t.Setenv("SHAREPOINT_ENABLED", c.enabled)
			t.Setenv("SHAREPOINT_TENANT_ALLOWLIST", c.list)
			if got := SharePointEnabled(c.tenant); got != c.want {
				t.Fatalf("SharePointEnabled(%d) = %v, want %v", c.tenant, got, c.want)
			}
		})
	}
}

func TestSharePointConnectorVisibleByDefault(t *testing.T) {
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	t.Setenv("SHAREPOINT_ENABLED", "")
	var found bool
	for _, meta := range ListAvailableConnectors() {
		if meta.Type == "sharepoint" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("sharepoint connector missing from registry")
	}
}
