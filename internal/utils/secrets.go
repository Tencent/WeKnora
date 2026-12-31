package utils

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"sync"
)

// IsPlaceholderSecret reports whether raw matches any known public example or
// documentation placeholder secret from .env.example / deployment templates.
// All secret loaders (AES, HMAC, JWT, OIDC state) must reject these values so
// production instances never sign or encrypt under publicly known keys.
func IsPlaceholderSecret(raw string) bool {
	switch strings.TrimSpace(raw) {
	case "weknora-system-aes-key-32bytes!!",
		"your-32-byte-long-encryption-key!",
		"weknora-jwt-secret",
		"CHANGE-ME-jwt-secret":
		return true
	default:
		return false
	}
}

// HasConfiguredSigningEnv reports whether the operator explicitly set either
// SYSTEM_SIGNING_KEY or SYSTEM_AES_KEY in the process environment. Callers
// outside internal/utils should use this helper instead of os.Getenv directly.
func HasConfiguredSigningEnv() bool {
	return strings.TrimSpace(os.Getenv("SYSTEM_SIGNING_KEY")) != "" ||
		strings.TrimSpace(os.Getenv("SYSTEM_AES_KEY")) != ""
}

// ConfiguredJWTSecret returns the validated JWT_SECRET from the environment,
// rejecting empty strings and known public placeholders.
func ConfiguredJWTSecret() (string, bool) {
	envSecret := strings.TrimSpace(os.Getenv("JWT_SECRET"))
	if envSecret == "" || IsPlaceholderSecret(envSecret) {
		return "", false
	}
	return envSecret, true
}

var (
	processJWTSecretOnce sync.Once
	processJWTSecret     string
)

// ProcessJWTSecret returns the validated process-wide JWT secret, falling back
// to a cryptographically random 32-byte secret when JWT_SECRET is unset or a
// known public placeholder.
func ProcessJWTSecret() string {
	processJWTSecretOnce.Do(func() {
		if configured, ok := ConfiguredJWTSecret(); ok {
			processJWTSecret = configured
			return
		}
		randomBytes := make([]byte, 32)
		if _, err := rand.Read(randomBytes); err != nil {
			panic(fmt.Sprintf("failed to generate process JWT secret: %v", err))
		}
		processJWTSecret = base64.StdEncoding.EncodeToString(randomBytes)
	})
	return processJWTSecret
}

// DeriveDomainKey derives a 32-byte purpose-separated subkey from master using
// HMAC-SHA256 so distinct subsystems (e.g. OIDC state, presigned URLs, Asynq
// task signatures) do not reuse raw master key material directly.
// Returns nil when master or domain is empty.
func DeriveDomainKey(master []byte, domain string) []byte {
	domain = strings.TrimSpace(domain)
	if len(master) == 0 || domain == "" {
		return nil
	}
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte("weknora:kdf:v1:"))
	mac.Write([]byte(domain))
	return mac.Sum(nil)
}
