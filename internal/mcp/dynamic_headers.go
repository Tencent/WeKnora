package mcp

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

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
// session's secrets. Secrets are read only when the service belongs to the
// session's workspace: a shared agent runs services of the workspace that
// shared it, and the borrower's secrets must not reach them. It returns nil
// when the service maps none, and a
// *MissingSessionSecretError when a required secret is unset. Errors never
// contain a secret value.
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
		if mapping.Source == types.MCPDynamicHeaderSourceSessionSecret {
			value = values[mapping.Name]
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

func (m *MCPManager) sessionSecretSource() SessionSecretSource {
	if m == nil {
		return nil
	}
	m.secretsMu.RLock()
	defer m.secretsMu.RUnlock()
	return m.secrets
}
