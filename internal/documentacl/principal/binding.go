package principal

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ParseAPIKeyBindings loads trusted deployment bindings keyed by the
// globally unique native tenant API key ID. Authentication has already checked
// the key and its tenant before the resolver is called.
func ParseAPIKeyBindings(value string) (NamespaceBinding, error) {
	namespaces := map[uint64]string{}
	if strings.TrimSpace(value) != "" {
		if err := json.Unmarshal([]byte(value), &namespaces); err != nil || namespaces == nil {
			return nil, errors.New("API key bindings must be a JSON object")
		}
	}
	for keyID, namespace := range namespaces {
		if keyID == 0 || namespace == "" || strings.TrimSpace(namespace) != namespace {
			return nil, fmt.Errorf("invalid binding for API key %d", keyID)
		}
	}
	return func(tenantID int64, keyID uint64) (string, error) {
		namespace := namespaces[keyID]
		if tenantID <= 0 || namespace == "" {
			return "", ErrUnsupportedCaller
		}
		return namespace, nil
	}, nil
}
