package types

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Tencent/WeKnora/internal/utils"
)

// MCPDynamicHeaderSource names where a dynamic header takes its value from.
type MCPDynamicHeaderSource string

// MCPDynamicHeaderSourceSessionSecret reads a session secret set through the
// session secrets API.
const MCPDynamicHeaderSourceSessionSecret MCPDynamicHeaderSource = "session_secret"

// MCPDynamicHeader maps a per-session value to a request header that is added
// to this service's tools/call requests only. It holds names, never values.
type MCPDynamicHeader struct {
	Header string                 `json:"header"`
	Source MCPDynamicHeaderSource `json:"source" enums:"session_secret"`
	Name   string                 `json:"name"`
	// Required makes a call fail, before any approval prompt and without
	// contacting the server, when the session has no value for Name.
	Required bool `json:"required,omitempty"`
}

// ErrInvalidMCPDynamicHeaders rejects a dynamic_headers configuration.
var ErrInvalidMCPDynamicHeaders = errors.New("invalid dynamic_headers")

const (
	maxMCPDynamicHeaders         = 16
	maxMCPDynamicHeaderNameBytes = 128
)

// reservedDynamicHeaders adds to utils.IsReservedHeader the headers that
// negotiate content or control the connection, which the transport owns.
var reservedDynamicHeaders = map[string]bool{
	"accept": true, "cookie": true, "expect": true, "keep-alive": true,
	"proxy-authorization": true, "te": true, "upgrade": true,
}

// ValidateMCPDynamicHeaders checks the service's dynamic header mappings
// against its final configuration. Both mcp-go transports let a static header
// win over a request header of the same name, so a colliding mapping would be
// dropped silently on one transport and not the other; such mappings are
// rejected instead.
func ValidateMCPDynamicHeaders(s *MCPService) error {
	if s == nil || s.AuthConfig == nil || len(s.AuthConfig.DynamicHeaders) == 0 {
		return nil
	}
	if s.IsBuiltin {
		return fmt.Errorf("%w: not allowed on built-in services", ErrInvalidMCPDynamicHeaders)
	}
	if s.TransportType == MCPTransportStdio {
		return fmt.Errorf("%w: not supported for stdio transport", ErrInvalidMCPDynamicHeaders)
	}
	if len(s.AuthConfig.DynamicHeaders) > maxMCPDynamicHeaders {
		return fmt.Errorf("%w: at most %d mappings", ErrInvalidMCPDynamicHeaders, maxMCPDynamicHeaders)
	}
	static := map[string]bool{}
	for name := range s.Headers {
		static[http.CanonicalHeaderKey(strings.TrimSpace(name))] = true
	}
	for name := range s.AuthConfig.CustomHeaders {
		static[http.CanonicalHeaderKey(strings.TrimSpace(name))] = true
	}
	if s.AuthConfig.AuthType == MCPAuthAPIKey && s.AuthConfig.APIKeyHeader != "" {
		static[http.CanonicalHeaderKey(s.AuthConfig.APIKeyHeader)] = true
	}
	seen := map[string]bool{}
	for _, h := range s.AuthConfig.DynamicHeaders {
		if err := validateMCPDynamicHeader(h); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidMCPDynamicHeaders, err)
		}
		key := http.CanonicalHeaderKey(h.Header)
		if static[key] {
			return fmt.Errorf("%w: header %q is already set by this service's static headers",
				ErrInvalidMCPDynamicHeaders, h.Header)
		}
		if seen[key] {
			return fmt.Errorf("%w: header %q is mapped more than once", ErrInvalidMCPDynamicHeaders, h.Header)
		}
		seen[key] = true
	}
	return nil
}

// validateMCPDynamicHeader checks one mapping on its own. Authorization and
// the API key headers are reserved, so they cannot be taken from a session.
func validateMCPDynamicHeader(h MCPDynamicHeader) error {
	if h.Header == "" {
		return errors.New("header is required")
	}
	if len(h.Header) > maxMCPDynamicHeaderNameBytes {
		return fmt.Errorf("header name exceeds %d bytes", maxMCPDynamicHeaderNameBytes)
	}
	for _, r := range h.Header {
		if !isHTTPTokenChar(r) {
			return fmt.Errorf("header %q is not a valid header name", h.Header)
		}
	}
	lower := strings.ToLower(h.Header)
	if utils.IsReservedHeader(lower) || reservedDynamicHeaders[lower] || strings.HasPrefix(lower, "mcp-") {
		return fmt.Errorf("header %q is reserved", h.Header)
	}
	if h.Source != MCPDynamicHeaderSourceSessionSecret {
		return fmt.Errorf("header %q: source must be %q", h.Header, MCPDynamicHeaderSourceSessionSecret)
	}
	if err := ValidateSessionSecretName(h.Name); err != nil {
		return fmt.Errorf("header %q: %v", h.Header, err)
	}
	return nil
}
