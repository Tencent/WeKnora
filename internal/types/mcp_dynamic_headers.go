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

const (
	// MCPDynamicHeaderSourceSessionSecret reads a session secret set through
	// the session secrets API.
	MCPDynamicHeaderSourceSessionSecret MCPDynamicHeaderSource = "session_secret"
	// MCPDynamicHeaderSourceBuiltin reads a value WeKnora knows about the
	// caller, named by one of the MCPBuiltin* constants.
	MCPDynamicHeaderSourceBuiltin MCPDynamicHeaderSource = "builtin"
)

// Built-in values a dynamic header can carry. The principal values describe
// the caller as MCP OAuth identifies it, so an embed chat that sends a visitor
// ID reports the visitor rather than the chat session.
const (
	// MCPBuiltinPrincipalType is the caller's principal type, e.g. "web_user".
	MCPBuiltinPrincipalType = "principal.type"
	// MCPBuiltinPrincipalID is the caller's principal ID, e.g. a user UUID.
	// IDs are unique only within a principal type.
	MCPBuiltinPrincipalID = "principal.id"
	// MCPBuiltinActingVia names what runs on the caller's behalf, such as an
	// automation. The header is left out when the caller acts in person.
	MCPBuiltinActingVia = "acting_via"
	// MCPBuiltinConversationID identifies the conversation, so a service can
	// keep per-chat state apart for one caller. It is derived from the service
	// and session IDs: stable across turns, different for each new or forked
	// chat and for each service, and never the session ID itself.
	MCPBuiltinConversationID = "conversation.id"
)

var mcpBuiltinValues = map[string]bool{
	MCPBuiltinPrincipalType: true, MCPBuiltinPrincipalID: true, MCPBuiltinActingVia: true,
	MCPBuiltinConversationID: true,
}

// MCPDynamicHeader maps a per-call value to a request header that is added
// to this service's tools/call requests only. It holds names, never values.
type MCPDynamicHeader struct {
	Header string                 `json:"header"`
	Source MCPDynamicHeaderSource `json:"source" enums:"session_secret,builtin"`
	// Name is a session secret name, or a built-in value such as
	// "principal.id" when Source is "builtin".
	Name string `json:"name"`
	// Required makes a call fail, before any approval prompt and without
	// contacting the server, when the session has no value for Name. It
	// applies to session secrets only.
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
	switch h.Source {
	case MCPDynamicHeaderSourceSessionSecret:
		if err := ValidateSessionSecretName(h.Name); err != nil {
			return fmt.Errorf("header %q: %v", h.Header, err)
		}
	case MCPDynamicHeaderSourceBuiltin:
		if !mcpBuiltinValues[h.Name] {
			return fmt.Errorf("header %q: unknown built-in value %q", h.Header, h.Name)
		}
		if h.Required {
			return fmt.Errorf("header %q: required applies to session secrets only", h.Header)
		}
	default:
		return fmt.Errorf("header %q: source must be %q or %q",
			h.Header, MCPDynamicHeaderSourceSessionSecret, MCPDynamicHeaderSourceBuiltin)
	}
	return nil
}
