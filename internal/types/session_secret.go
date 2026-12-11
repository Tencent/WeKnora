package types

import (
	"errors"
	"fmt"
	"regexp"
	"time"
)

// SessionSecretMaxBytes bounds one session secret. The value travels as an
// HTTP header, where most servers reject a header section much larger than this.
const SessionSecretMaxBytes = 8 << 10

var sessionSecretNamePattern = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// SessionSecret is a write-only value an API caller attached to one session.
// MCP services that map it in auth_config.dynamic_headers receive it as a
// request header on tools/call. TenantID is the session's workspace and is
// kept for cleanup; lookups go by the globally unique session ID.
type SessionSecret struct {
	TenantID  uint64 `gorm:"not null"`
	SessionID string `gorm:"type:varchar(36);primaryKey"`
	Name      string `gorm:"type:varchar(64);primaryKey"`
	// SecretEncrypted is always AES-GCM ciphertext. json:"-" keeps it out of
	// every response body by construction.
	SecretEncrypted string `json:"-" gorm:"type:text;not null"`
	ExpiresAt       *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// TableName pins the table name.
func (SessionSecret) TableName() string { return "session_secrets" }

// SessionSecretStatus is what the API reports about a stored secret: that it
// exists and when, never its value.
type SessionSecretStatus struct {
	Configured bool       `json:"configured"`
	UpdatedAt  time.Time  `json:"updated_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
}

// ValidateSessionSecretName accepts lowercase letters, digits and underscores,
// 1 to 64 characters.
func ValidateSessionSecretName(name string) error {
	if !sessionSecretNamePattern.MatchString(name) {
		return errors.New("secret name must be 1-64 lowercase letters, digits or underscores")
	}
	return nil
}

// ValidateSessionSecretValue rejects values that cannot be sent as a header
// value as-is: empty, oversized, or containing control characters such as
// CR/LF, which would split the header.
func ValidateSessionSecretValue(value string) error {
	if value == "" {
		return errors.New("secret is required")
	}
	if len(value) > SessionSecretMaxBytes {
		return fmt.Errorf("secret exceeds %d bytes", SessionSecretMaxBytes)
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return errors.New("secret must not contain control characters")
		}
	}
	return nil
}
