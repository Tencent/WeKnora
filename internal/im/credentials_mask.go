package im

import (
	"encoding/json"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// MaskedCredentialValue marks a credential field whose stored value is not
// returned to clients. It is a single fixed token, never a variant of the
// real value, so nothing about the secret leaks through length or shape.
const MaskedCredentialValue = "__WEKNORA_CREDENTIAL_SET__"

// SensitiveCredentialKey reports whether a credential field is authentication
// material rather than a routing or identity value. Identifiers (bot_id,
// corp_id, app_id), endpoints and numbers stay readable so operators can
// recognize the channel and uniqueness checks keep working; everything used to
// authenticate is sealed at rest and masked in responses.
func SensitiveCredentialKey(key string) bool {
	normalized := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(key), "-", "_"))
	switch normalized {
	case "encoding_aes_key", "encrypt_key", "aes_key", "signing_secret", "webhook_secret":
		return true
	}
	for _, marker := range []string{"secret", "token", "password", "passwd", "private_key"} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

// MaskCredentials returns the client-facing form of a channel's credentials:
// every secret value replaced by MaskedCredentialValue, every other field
// untouched. Non-object payloads (a malformed legacy row) are reduced to an
// empty object rather than being echoed back.
func MaskCredentials(creds types.JSON) types.JSON {
	values, err := ParseCredentials(creds)
	if err != nil {
		return types.JSON("{}")
	}
	masked := make(map[string]any, len(values))
	for key, value := range values {
		if s, ok := value.(string); ok && s != "" && SensitiveCredentialKey(key) {
			masked[key] = MaskedCredentialValue
			continue
		}
		masked[key] = value
	}
	out, err := json.Marshal(masked)
	if err != nil {
		return types.JSON("{}")
	}
	return types.JSON(out)
}

// MergeCredentialUpdate applies a client-submitted credentials object on top of
// the stored one. A field the client sends back as MaskedCredentialValue, or
// omits entirely, keeps its stored value; any other value replaces it. Without
// this, an edit that only changes the channel name would overwrite the real
// secrets with the mask.
func MergeCredentialUpdate(stored, submitted types.JSON) types.JSON {
	submittedValues, err := ParseCredentials(submitted)
	if err != nil {
		// The handler rejects malformed JSON before reaching this point; if a
		// caller slips through, keep the stored value rather than erasing it.
		return stored
	}
	storedValues, err := ParseCredentials(stored)
	if err != nil {
		storedValues = map[string]any{}
	}
	merged := make(map[string]any, len(storedValues)+len(submittedValues))
	for key, value := range storedValues {
		merged[key] = value
	}
	for key, value := range submittedValues {
		if s, ok := value.(string); ok && s == MaskedCredentialValue {
			continue
		}
		merged[key] = value
	}
	out, err := json.Marshal(merged)
	if err != nil {
		return stored
	}
	return types.JSON(out)
}
