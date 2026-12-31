package im

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"

	"github.com/Tencent/WeKnora/internal/utils"
)

// Credentials stores an IM channel's JSON credentials object.
//
// When SYSTEM_AES_KEY is configured, every non-empty string value inside the
// JSON object is AES-256-GCM encrypted (with the "enc:v1:" prefix) in Value()
// before writing to PostgreSQL/SQLite without mutating the in-memory plaintext.
// Scan() transparently decrypts "enc:v1:" values and passes legacy plaintext
// rows through verbatim; unreadable ciphertexts (missing or rotated key) are
// logged and blanked so list endpoints stay available without leaking
// ciphertext upstream.
type Credentials []byte

// Value implements driver.Valuer.
func (c Credentials) Value() (driver.Value, error) {
	trimmed := bytes.TrimSpace(c)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []byte("{}"), nil
	}

	obj, err := decodeCredentialsObject(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid im_channels credentials JSON: %w", err)
	}
	if obj == nil {
		return []byte("{}"), nil
	}

	key := utils.GetAESKey()
	if key != nil {
		encrypted, encErr := encryptCredentialValue(obj, key, "")
		if encErr != nil {
			return nil, encErr
		}
		obj, _ = encrypted.(map[string]any)
	} else if hasReservedEncPrefix(obj) {
		return nil, errors.New("im_channels credentials cannot store reserved enc:v1: prefix without SYSTEM_AES_KEY")
	}
	return json.Marshal(obj)
}

// Scan implements sql.Scanner.
func (c *Credentials) Scan(value interface{}) error {
	if value == nil {
		*c = nil
		return nil
	}

	var raw []byte
	switch v := value.(type) {
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return fmt.Errorf("Credentials.Scan: unsupported type %T", value)
	}

	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*c = nil
		return nil
	}

	obj, err := decodeCredentialsObject(trimmed)
	if err != nil {
		// Isolate legacy non-object/corrupted rows so multi-tenant Find queries
		// (e.g. LoadAndStartChannels) still load healthy channels and admins
		// can repair the bad row via PUT.
		log.Printf("[crypto] im_channels credentials: invalid JSON object (%v), treating as unconfigured", err)
		*c = Credentials("{}")
		return nil
	}
	if obj == nil {
		*c = nil
		return nil
	}

	decrypted, changed := decryptCredentialValue(obj, "")
	if !changed {
		copied := make([]byte, len(trimmed))
		copy(copied, trimmed)
		*c = Credentials(copied)
		return nil
	}

	out, err := json.Marshal(decrypted)
	if err != nil {
		return err
	}
	*c = Credentials(out)
	return nil
}

// MarshalJSON implements json.Marshaler.
func (c Credentials) MarshalJSON() ([]byte, error) {
	if len(c) == 0 {
		return []byte("null"), nil
	}
	return c, nil
}

// UnmarshalJSON implements json.Unmarshaler.
func (c *Credentials) UnmarshalJSON(data []byte) error {
	if c == nil {
		return errors.New("Credentials: UnmarshalJSON on nil pointer")
	}
	copied := make([]byte, len(data))
	copy(copied, data)
	*c = Credentials(copied)
	return nil
}

// ValidateCredentialsJSON verifies that raw is empty, JSON null, or a valid
// JSON object so non-object payloads are rejected with 400 before persistence.
func ValidateCredentialsJSON(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if _, err := decodeCredentialsObject(trimmed); err != nil {
		return errors.New("credentials must be a JSON object")
	}
	return nil
}

// IsEmptyOrNullCredentials reports whether raw is empty or the JSON null literal.
func IsEmptyOrNullCredentials(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

// IsEmptyCredentialsObject reports whether raw is empty, JSON null, or an empty
// JSON object ({}). Used on UpdateIMChannel so metadata-only edits sending {}
// preserve the stored credentials instead of wiping them.
func IsEmptyCredentialsObject(raw []byte) bool {
	if IsEmptyOrNullCredentials(raw) {
		return true
	}
	obj, err := decodeCredentialsObject(bytes.TrimSpace(raw))
	return err == nil && len(obj) == 0
}

func decodeCredentialsObject(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, errors.New("unexpected trailing JSON data")
	}
	return obj, nil
}

func hasReservedEncPrefix(v any) bool {
	switch val := v.(type) {
	case string:
		return strings.HasPrefix(val, utils.EncPrefix)
	case map[string]any:
		for _, child := range val {
			if hasReservedEncPrefix(child) {
				return true
			}
		}
	case []any:
		for _, elem := range val {
			if hasReservedEncPrefix(elem) {
				return true
			}
		}
	}
	return false
}

func encryptCredentialValue(v any, key []byte, path string) (any, error) {
	switch val := v.(type) {
	case string:
		if val == "" {
			return val, nil
		}
		enc, err := utils.EncryptAESGCMAlways(val, key)
		if err != nil {
			return nil, fmt.Errorf("encrypt im_channels.credentials.%s: %w", path, err)
		}
		return enc, nil
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, child := range val {
			childPath := k
			if path != "" {
				childPath = path + "." + k
			}
			enc, err := encryptCredentialValue(child, key, childPath)
			if err != nil {
				return nil, err
			}
			out[k] = enc
		}
		return out, nil
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			elemPath := fmt.Sprintf("%s[%d]", path, i)
			enc, err := encryptCredentialValue(elem, key, elemPath)
			if err != nil {
				return nil, err
			}
			out[i] = enc
		}
		return out, nil
	default:
		return v, nil
	}
}

func decryptCredentialValue(v any, path string) (any, bool) {
	switch val := v.(type) {
	case string:
		if val == "" || !strings.HasPrefix(val, utils.EncPrefix) {
			return val, false
		}
		if plain, ok := utils.DecryptStoredSecretLenient(val); ok {
			return plain, true
		}
		log.Printf(
			"[crypto] im_channels credentials %q: decrypt failed "+
				"(SYSTEM_AES_KEY missing/rotated?), treating as unconfigured",
			path,
		)
		return "", true
	case map[string]any:
		changed := false
		for k, child := range val {
			childPath := k
			if path != "" {
				childPath = path + "." + k
			}
			dec, childChanged := decryptCredentialValue(child, childPath)
			if childChanged {
				val[k] = dec
				changed = true
			}
		}
		return val, changed
	case []any:
		changed := false
		for i, elem := range val {
			elemPath := fmt.Sprintf("%s[%d]", path, i)
			dec, elemChanged := decryptCredentialValue(elem, elemPath)
			if elemChanged {
				val[i] = dec
				changed = true
			}
		}
		return val, changed
	default:
		return v, false
	}
}

// ParseCredentials parses the JSONB credentials field into a map.
func ParseCredentials(data []byte) (map[string]any, error) {
	if len(data) == 0 {
		return map[string]any{}, nil
	}
	var creds map[string]any
	if err := json.Unmarshal(data, &creds); err != nil {
		return nil, err
	}
	return creds, nil
}

// GetString safely extracts a string value from a credentials map.
func GetString(creds map[string]any, key string) string {
	if v, ok := creds[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// GetBool reads a boolean from JSON credentials (bool, string "true"/"1", or non-zero number).
func GetBool(creds map[string]any, key string) bool {
	v, ok := creds[key]
	if !ok {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.TrimSpace(strings.ToLower(x))
		return s == "true" || s == "1" || s == "yes"
	case float64:
		return x != 0
	case int:
		return x != 0
	default:
		return false
	}
}
