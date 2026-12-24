package types

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func dynamicHeaderService(auth *MCPAuthConfig, headers MCPHeaders) *MCPService {
	return &MCPService{TransportType: MCPTransportHTTPStreamable, Headers: headers, AuthConfig: auth}
}

func scopeMapping(header string) MCPDynamicHeader {
	return MCPDynamicHeader{Header: header, Source: MCPDynamicHeaderSourceSessionSecret, Name: "scope_token"}
}

func mappingOnly(header string) *MCPService {
	return dynamicHeaderService(&MCPAuthConfig{DynamicHeaders: []MCPDynamicHeader{scopeMapping(header)}}, nil)
}

func tooManyMappings() *MCPService {
	mappings := make([]MCPDynamicHeader, 17)
	for i := range mappings {
		mappings[i] = scopeMapping(fmt.Sprintf("X-Scope-%d", i))
	}
	return dynamicHeaderService(&MCPAuthConfig{DynamicHeaders: mappings}, nil)
}

func TestValidateMCPDynamicHeadersAcceptsMappings(t *testing.T) {
	s := dynamicHeaderService(&MCPAuthConfig{
		AuthType:      MCPAuthAPIKey,
		APIKeyHeader:  "X-Provider-Key",
		CustomHeaders: map[string]string{"X-Static": "v"},
		DynamicHeaders: []MCPDynamicHeader{
			scopeMapping("X-Scope-Token"),
			{Header: "X-Tenant", Source: MCPDynamicHeaderSourceSessionSecret, Name: "tenant_id", Required: true},
		},
	}, MCPHeaders{"X-Other": "v"})
	require.NoError(t, ValidateMCPDynamicHeaders(s))
	require.NoError(t, ValidateMCPDynamicHeaders(dynamicHeaderService(nil, nil)))
	limit := tooManyMappings()
	limit.AuthConfig.DynamicHeaders = limit.AuthConfig.DynamicHeaders[:16]
	limit.AuthConfig.DynamicHeaders[0].Header = "X-" + strings.Repeat("a", 126)
	require.NoError(t, ValidateMCPDynamicHeaders(limit), "16 mappings and a 128-byte header name are allowed")
}

func TestValidateMCPDynamicHeadersRejectsUnsafeMappings(t *testing.T) {
	cases := map[string]*MCPService{
		"empty header":      mappingOnly(""),
		"invalid header":    mappingOnly("X Scope"),
		"header with colon": mappingOnly("X-A:b"),
		"authorization":     mappingOnly("authorization"),
		"default api key":   mappingOnly("X-API-Key"),
		"host":              mappingOnly("Host"),
		"cookie":            mappingOnly("Cookie"),
		"mcp prefix":        mappingOnly("Mcp-Session-Id"),
		"mcp param":         mappingOnly("mcp-param-x"),
		"accept":            mappingOnly("Accept"),
		"proxy auth":        mappingOnly("proxy-authorization"),
		"upgrade":           mappingOnly("Upgrade"),
		"te":                mappingOnly("TE"),
		"keep-alive":        mappingOnly("Keep-Alive"),
		"expect":            mappingOnly("expect"),
		"long header":       mappingOnly("X-" + strings.Repeat("a", 127)),
		"too many mappings": tooManyMappings(),
		"unknown source": dynamicHeaderService(&MCPAuthConfig{DynamicHeaders: []MCPDynamicHeader{
			{Header: "X-Scope", Source: "request_header", Name: "scope_token"},
		}}, nil),
		"bad secret name": dynamicHeaderService(&MCPAuthConfig{DynamicHeaders: []MCPDynamicHeader{
			{Header: "X-Scope", Source: MCPDynamicHeaderSourceSessionSecret, Name: "Scope-Token"},
		}}, nil),
		"duplicate header": dynamicHeaderService(&MCPAuthConfig{DynamicHeaders: []MCPDynamicHeader{
			scopeMapping("X-Scope"), scopeMapping("x-scope"),
		}}, nil),
		"static header": dynamicHeaderService(
			&MCPAuthConfig{DynamicHeaders: []MCPDynamicHeader{scopeMapping("x-static")}}, MCPHeaders{"X-Static": "v"}),
		"custom header": dynamicHeaderService(&MCPAuthConfig{
			CustomHeaders:  map[string]string{"X-Scope": "v"},
			DynamicHeaders: []MCPDynamicHeader{scopeMapping("X-SCOPE")},
		}, nil),
		"api key header": dynamicHeaderService(&MCPAuthConfig{
			AuthType: MCPAuthAPIKey, APIKeyHeader: "X-Provider-Key",
			DynamicHeaders: []MCPDynamicHeader{scopeMapping("x-provider-key")},
		}, nil),
		"stdio": {TransportType: MCPTransportStdio, AuthConfig: &MCPAuthConfig{
			DynamicHeaders: []MCPDynamicHeader{scopeMapping("X-Scope")},
		}},
		"builtin": {TransportType: MCPTransportSSE, IsBuiltin: true, AuthConfig: &MCPAuthConfig{
			DynamicHeaders: []MCPDynamicHeader{scopeMapping("X-Scope")},
		}},
	}
	for name, s := range cases {
		t.Run(name, func(t *testing.T) {
			err := ValidateMCPDynamicHeaders(s)
			require.True(t, errors.Is(err, ErrInvalidMCPDynamicHeaders), "got %v", err)
		})
	}
}

// Dynamic headers never reach tools/list, so editing them must not mark a
// saved tool directory stale.
func TestMCPConfigFingerprintIgnoresDynamicHeaders(t *testing.T) {
	url := "https://mcp.example.com"
	s := &MCPService{TransportType: MCPTransportHTTPStreamable, URL: &url, AuthConfig: &MCPAuthConfig{
		CustomHeaders: map[string]string{"X-Static": "v"},
	}}
	before := MCPConfigFingerprint(s)
	s.AuthConfig.DynamicHeaders = []MCPDynamicHeader{scopeMapping("X-Scope")}
	require.Equal(t, before, MCPConfigFingerprint(s))
	require.Len(t, s.AuthConfig.DynamicHeaders, 1, "the fingerprint must not modify the service")
	s.AuthConfig.CustomHeaders["X-Static"] = "changed"
	require.NotEqual(t, before, MCPConfigFingerprint(s))
}

func TestMCPConfigFingerprintFirstDynamicHeader(t *testing.T) {
	s := &MCPService{TransportType: MCPTransportHTTPStreamable}
	before := MCPConfigFingerprint(s)
	legacy := mcpConfigFingerprint(s, json.RawMessage("{}"))
	require.NotEqual(t, before, legacy)
	s.AuthConfig = &MCPAuthConfig{DynamicHeaders: []MCPDynamicHeader{scopeMapping("X-Scope")}}
	require.Equal(t, before, MCPConfigFingerprint(s))
	require.True(t, MatchesMCPConfig(s, legacy))
	s.AuthConfig.DynamicHeaders = nil
	require.Equal(t, before, MCPConfigFingerprint(s))
	require.True(t, MatchesMCPConfig(s, legacy))
	s.AuthConfig.Token = "static"
	require.False(t, MatchesMCPConfig(s, legacy))
	require.False(t, MatchesMCPConfig(s, before))
}

func builtinMapping(header, name string) MCPDynamicHeader {
	return MCPDynamicHeader{Header: header, Source: MCPDynamicHeaderSourceBuiltin, Name: name}
}

func TestValidateMCPDynamicHeadersAcceptsBuiltinValues(t *testing.T) {
	s := dynamicHeaderService(&MCPAuthConfig{DynamicHeaders: []MCPDynamicHeader{
		scopeMapping("X-Scope-Token"),
		builtinMapping("X-Caller-Type", MCPBuiltinPrincipalType),
		builtinMapping("X-Caller-Id", MCPBuiltinPrincipalID),
		builtinMapping("X-Acting-Via", MCPBuiltinActingVia),
		builtinMapping("X-Conversation-Id", MCPBuiltinConversationID),
	}}, nil)
	require.NoError(t, ValidateMCPDynamicHeaders(s))
}

func TestValidateMCPDynamicHeadersRejectsInvalidBuiltinValues(t *testing.T) {
	required := builtinMapping("X-Caller-Id", MCPBuiltinPrincipalID)
	required.Required = true
	cases := map[string]MCPDynamicHeader{
		"unknown name":    builtinMapping("X-Caller", "user.email"),
		"secret name":     builtinMapping("X-Caller", "scope_token"),
		"empty name":      builtinMapping("X-Caller", ""),
		"required":        required,
		"reserved header": builtinMapping("Authorization", MCPBuiltinPrincipalID),
		"secret source, dotted": {
			Header: "X-Caller", Source: MCPDynamicHeaderSourceSessionSecret, Name: "principal.id",
		},
	}
	for name, mapping := range cases {
		t.Run(name, func(t *testing.T) {
			s := dynamicHeaderService(&MCPAuthConfig{DynamicHeaders: []MCPDynamicHeader{mapping}}, nil)
			require.ErrorIs(t, ValidateMCPDynamicHeaders(s), ErrInvalidMCPDynamicHeaders)
		})
	}
}
