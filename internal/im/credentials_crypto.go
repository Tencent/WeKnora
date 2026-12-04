package im

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// IM channel credentials hold bot tokens, app secrets and webhook signing keys.
// They are sealed value-by-value with AES-256-GCM under SYSTEM_AES_KEY using
// the same enc:v1: envelope as data-source and MCP credentials, so:
//
//   - the column stays valid JSON and every existing reader keeps working;
//   - rows written before this change (plaintext, no prefix) stay readable and
//     are sealed the next time the channel is saved;
//   - a value that cannot be decrypted is reported and blanked instead of
//     being handed to an adapter as if it were a credential.
//
// Sealing at the model boundary (BeforeSave/AfterFind) keeps every adapter,
// webhook signature check and the bot-identity index on plaintext in memory, so
// there is no second code path that has to remember to decrypt.

// SealCredentialStrings encrypts every non-empty string value of a credentials
// object. Non-string values (numbers, bools, nested objects) pass through, and
// already sealed values are left as they are, so sealing twice is harmless.
// A deployment without SYSTEM_AES_KEY keeps plaintext, exactly like the other
// credential stores, rather than failing every channel save.
func SealCredentialStrings(creds types.JSON) (types.JSON, error) {
	if len(creds) == 0 {
		return creds, nil
	}
	values, err := ParseCredentials(creds)
	if err != nil {
		return creds, nil // not an object: nothing to seal, keep as stored
	}
	key := secutils.GetAESKey()
	if key == nil {
		return creds, nil
	}
	sealed := make(map[string]any, len(values))
	changed := false
	for name, value := range values {
		s, ok := value.(string)
		// Only authentication material is sealed. Identifiers, endpoints and
		// numbers stay readable so the column stays diagnosable and operator
		// queries keep working.
		if !ok || s == "" || !SensitiveCredentialKey(name) {
			sealed[name] = value
			continue
		}
		encrypted, err := secutils.EncryptAESGCM(s, key)
		if err != nil {
			return nil, fmt.Errorf("field %q: %w", name, err)
		}
		sealed[name] = encrypted
		changed = changed || encrypted != s
	}
	if !changed {
		return creds, nil
	}
	return marshalCredentials(sealed)
}

// UnsealCredentialStrings decrypts sealed values back to plaintext. Values
// without the enc:v1: prefix are returned untouched, so legacy rows keep
// working.
//
// A field that has the prefix but cannot be decrypted is blanked and reported:
// keeping the ciphertext would make the next save seal it a second time and
// corrupt the value, while handing it to an adapter would authenticate with
// garbage. Blanking matches the data-source credential load path and surfaces
// as "credential not configured" so an operator re-enters it.
func UnsealCredentialStrings(creds types.JSON) (types.JSON, error) {
	if len(creds) == 0 {
		return creds, nil
	}
	values, err := ParseCredentials(creds)
	if err != nil {
		return creds, nil
	}
	plain := make(map[string]any, len(values))
	var firstErr error
	changed := false
	for name, value := range values {
		s, ok := value.(string)
		if !ok || s == "" {
			plain[name] = value
			continue
		}
		decrypted, err := secutils.DecryptStoredSecret(s)
		if err != nil {
			plain[name] = ""
			changed = true
			if firstErr == nil {
				firstErr = fmt.Errorf("field %q: %w", name, err)
			}
			continue
		}
		plain[name] = decrypted
		changed = changed || decrypted != s
	}
	if firstErr != nil {
		logger.Warnf(context.Background(),
			"[IM] sealed channel credentials could not be decrypted (SYSTEM_AES_KEY missing or rotated?); "+
				"affected fields are blank until re-entered: %v",
			firstErr)
	}
	if !changed {
		return creds, nil
	}
	out, err := marshalCredentials(plain)
	if err != nil {
		return creds, err
	}
	return out, nil
}

func marshalCredentials(values map[string]any) (types.JSON, error) {
	out, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	return types.JSON(out), nil
}
