package mcp

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// ValidateServiceOutboundURLs validates every URL that the MCP transport or
// OAuth discovery flow may contact. It is intentionally called both at
// persistence boundaries and immediately before client construction so stale
// or imported rows cannot bypass the current SSRF policy.
func ValidateServiceOutboundURLs(service *types.MCPService) error {
	if service == nil {
		return fmt.Errorf("MCP service is required")
	}
	if service.URL != nil {
		serviceURL := strings.TrimSpace(*service.URL)
		if serviceURL != "" {
			if err := secutils.ValidateURLForSSRF(serviceURL); err != nil {
				return fmt.Errorf("MCP service URL failed SSRF validation: %w", err)
			}
		}
	}
	if service.AuthConfig != nil {
		// This identifier is sent to the browser, never fetched. Reject secrets
		// in userinfo or query strings, and fragments forbidden by RFC 8707.
		if resource := service.AuthConfig.Resource; resource != "" {
			u, err := url.Parse(resource)
			if err != nil || !u.IsAbs() || u.User != nil || strings.ContainsAny(resource, "?#") ||
				((u.Scheme == "http" || u.Scheme == "https") && u.Hostname() == "") {
				return fmt.Errorf("MCP OAuth resource must be an absolute URI without credentials, query or fragment")
			}
		}
		metadataURL := strings.TrimSpace(service.AuthConfig.AuthServerMetadataURL)
		if metadataURL != "" {
			if err := secutils.ValidateURLForSSRF(metadataURL); err != nil {
				return fmt.Errorf("MCP OAuth metadata URL failed SSRF validation: %w", err)
			}
		}
	}
	return nil
}
