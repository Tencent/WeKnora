package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// ToolHeaders are the headers one tools/call attempt adds. Secrets holds the
// subset whose values are session secrets; only those trigger result echo
// checks and upstream error hiding, since a tool may report the caller's own ID.
type ToolHeaders struct {
	Header  http.Header
	Secrets http.Header
}

// ToolHeaderResolver reads credentials for one tools/call attempt. It must
// never be kept on a shared client or used for metadata requests.
type ToolHeaderResolver func(context.Context) (ToolHeaders, error)

type toolHeadersKey struct{}

// SSE learns its POST endpoint from a server event. The SDK checks the
// host, but the scheme must also match. No redirect may replay the header,
// even to a login page or a different path on the same server.
type toolHeaderTransport struct {
	http.RoundTripper
	origin *url.URL
}

func (t *toolHeaderTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if h, ok := req.Context().Value(toolHeadersKey{}).(*toolHeaders); ok && len(h.sent) != 0 {
		if req.Response != nil || req.Method != http.MethodPost ||
			!strings.EqualFold(req.URL.Scheme, t.origin.Scheme) || !strings.EqualFold(req.URL.Host, t.origin.Host) {
			if req.Body != nil {
				_ = req.Body.Close()
			}
			return nil, fmt.Errorf("refused to forward MCP session headers to a different destination")
		}
	}
	return t.RoundTripper.RoundTrip(req)
}

// The SDK can issue multiple synchronous requests for a single CallTool.
// Keep the resolver and all values sent by those requests local to that call.
type toolHeaders struct {
	resolve     ToolHeaderResolver
	resolveErr  error
	sent        http.Header
	sentSecrets http.Header
}

func (h *toolHeaders) forRequest(ctx context.Context, base http.Header) (http.Header, error) {
	resolved, err := h.resolve(ctx)
	if err != nil {
		// The SDK wraps transport failures. A local refusal is not an
		// ambiguous remote execution and must retain its own diagnostic.
		h.resolveErr = err
		return nil, err
	}
	headers := resolved.Header
	if len(headers) == 0 {
		return base, nil
	}
	out := base.Clone()
	if out == nil {
		out = make(http.Header, len(headers))
	}
	for key := range headers {
		value := headers.Get(key)
		out.Set(key, value)
		h.sent.Add(key, value)
	}
	for key := range resolved.Secrets {
		h.sentSecrets.Add(key, resolved.Secrets.Get(key))
	}
	return out, nil
}

// SessionSecretSource returns the plaintext of a session's named secrets.
// Unset, expired and unreadable secrets are absent from the result, as are
// all secrets when the session is not in workspace tenantID.
type SessionSecretSource interface {
	SessionSecrets(ctx context.Context, tenantID uint64, sessionID string, names []string) (map[string]string, error)
}

// SetSessionSecretSource installs where dynamic headers read session secrets.
// Without one, every mapped secret reads as unset.
func (m *MCPManager) SetSessionSecretSource(src SessionSecretSource) {
	m.secretsMu.Lock()
	defer m.secretsMu.Unlock()
	m.secrets = src
}

// MissingSessionSecretError reports required session secrets that are not set.
// It carries names only, so it is safe to show to the model.
type MissingSessionSecretError struct {
	Service string
	Names   []string
}

func (e *MissingSessionSecretError) Error() string {
	return fmt.Sprintf("MCP service %q requires session secret(s) %s, which this conversation does not have. "+
		"The application that started the conversation must set them; do not retry.",
		e.Service, strings.Join(e.Names, ", "))
}

// DynamicHeaders builds the per-call headers that service maps from the
// session's secrets and from built-in values about the caller in ctx.
// Secrets are read only when the service belongs to the session's workspace:
// a shared agent runs services of the workspace that shared it, and the
// borrower's secrets must not reach them. Built-in values identify the caller
// but grant nothing, so they reach shared agents' services too; that is how
// such a service tells its callers apart. It returns nil when the service
// maps none, and a *MissingSessionSecretError when a required secret is
// unset. Errors never contain a secret value.
func (m *MCPManager) DynamicHeaders(
	ctx context.Context, service *types.MCPService, sessionID string,
) (http.Header, error) {
	if service == nil || service.AuthConfig == nil || len(service.AuthConfig.DynamicHeaders) == 0 {
		return nil, nil
	}
	mappings := service.AuthConfig.DynamicHeaders
	names := make([]string, 0, len(mappings))
	for _, mapping := range mappings {
		if mapping.Source == types.MCPDynamicHeaderSourceSessionSecret {
			names = append(names, mapping.Name)
		}
	}
	var values map[string]string
	if src := m.sessionSecretSource(); src != nil && sessionID != "" && len(names) > 0 {
		var err error
		if values, err = src.SessionSecrets(ctx, service.TenantID, sessionID, names); err != nil {
			logger.Warnf(ctx, "[MCP] read session secrets for service %s: %v", service.ID, err)
			return nil, fmt.Errorf("could not read the session secrets of MCP service %q", service.Name)
		}
	}
	headers := make(http.Header, len(mappings))
	var missing []string
	for _, mapping := range mappings {
		value := ""
		switch mapping.Source {
		case types.MCPDynamicHeaderSourceSessionSecret:
			value = values[mapping.Name]
		case types.MCPDynamicHeaderSourceBuiltin:
			value = builtinHeaderValue(ctx, mapping.Name, service.ID, sessionID)
		}
		if value == "" {
			if mapping.Required {
				missing = append(missing, mapping.Name)
			}
			continue
		}
		headers.Set(mapping.Header, value)
	}
	if len(missing) > 0 {
		return nil, &MissingSessionSecretError{Service: service.Name, Names: missing}
	}
	return headers, nil
}

// SessionSecretHeaders returns the headers among headers that service fills
// from session secrets.
func SessionSecretHeaders(service *types.MCPService, headers http.Header) http.Header {
	if service == nil || service.AuthConfig == nil || len(headers) == 0 {
		return nil
	}
	secrets := http.Header{}
	for _, mapping := range service.AuthConfig.DynamicHeaders {
		if mapping.Source != types.MCPDynamicHeaderSourceSessionSecret {
			continue
		}
		if value := headers.Get(mapping.Header); value != "" {
			secrets.Set(mapping.Header, value)
		}
	}
	return secrets
}

// builtinHeaderValue returns a built-in value about the caller or the
// conversation, or "" when ctx has no caller or the value does not apply.
func builtinHeaderValue(ctx context.Context, name, serviceID, sessionID string) string {
	principal := types.MCPOAuthPrincipalFromContext(ctx)
	switch name {
	case types.MCPBuiltinPrincipalType:
		return principal.Type
	case types.MCPBuiltinPrincipalID:
		return principal.ID
	case types.MCPBuiltinActingVia:
		return types.ActingViaFromContext(ctx)
	case types.MCPBuiltinConversationID:
		return conversationID(serviceID, sessionID)
	}
	return ""
}

// conversationID hashes the service and session IDs, so services cannot
// match their values against each other and the session ID, which other APIs
// accept, is not disclosed. Session IDs are random UUIDs, so the hash cannot
// be reversed by guessing.
func conversationID(serviceID, sessionID string) string {
	if serviceID == "" || sessionID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("weknora-mcp-conversation\x00" + serviceID + "\x00" + sessionID))
	return hex.EncodeToString(sum[:16])
}

func (m *MCPManager) sessionSecretSource() SessionSecretSource {
	if m == nil {
		return nil
	}
	m.secretsMu.RLock()
	defer m.secretsMu.RUnlock()
	return m.secrets
}

// Keep errors.Is/As working for retries and directory revalidation without
// formatting a server-provided response body into logs or model messages.
type privateToolError struct{ cause error }

func (e *privateToolError) Error() string { return "MCP request failed (upstream details withheld)" }
func (e *privateToolError) Unwrap() error { return e.cause }

// Reject an echoed credential before a result fans out to tools, logs, events
// and the model. Check decoded fields, including JSON keys and the serialized
// compatibility text some servers return alongside structuredContent.
func echoesSessionSecret(out *CallToolResult, headers http.Header) bool {
	for _, values := range headers {
		for _, value := range values {
			// HTTP strips surrounding spaces from header values.
			value = strings.Trim(value, " ")
			if value == "" {
				continue
			}
			quoted, _ := json.Marshal(value)
			escaped := string(quoted[1 : len(quoted)-1])
			contains := func(s string) bool {
				return strings.Contains(s, value) || (escaped != value && strings.Contains(s, escaped))
			}
			for _, item := range out.Content {
				if contains(item.Text) || contains(item.Data) || contains(item.URI) || contains(item.MimeType) {
					return true
				}
			}
			if containsSecretInJSON(out.StructuredContent, contains) {
				return true
			}
		}
	}
	return false
}

func containsSecretInJSON(v any, contains func(string) bool) bool {
	switch v := v.(type) {
	case string:
		return contains(v)
	case json.Number:
		return contains(v.String())
	case []any:
		for _, item := range v {
			if containsSecretInJSON(item, contains) {
				return true
			}
		}
	case map[string]any:
		for key, item := range v {
			if contains(key) || containsSecretInJSON(item, contains) {
				return true
			}
		}
	}
	return false
}
