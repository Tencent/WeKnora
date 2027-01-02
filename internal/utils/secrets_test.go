package utils

import (
	"bytes"
	"testing"
)

func TestIsPlaceholderSecret(t *testing.T) {
	for _, bad := range []string{
		"weknora-system-aes-key-32bytes!!",
		"your-32-byte-long-encryption-key!",
		"weknora-jwt-secret",
		"CHANGE-ME-jwt-secret",
	} {
		if !IsPlaceholderSecret(bad) {
			t.Errorf("expected %q to be rejected as placeholder", bad)
		}
	}
	if IsPlaceholderSecret("real-random-secret-material-123456") {
		t.Error("expected non-placeholder secret to be accepted")
	}
}

func TestConfiguredJWTSecretRejectsPlaceholders(t *testing.T) {
	t.Setenv("JWT_SECRET", "CHANGE-ME-jwt-secret")
	if got, ok := ConfiguredJWTSecret(); ok || got != "" {
		t.Fatalf("expected placeholder JWT_SECRET to be rejected, got (%q, %v)", got, ok)
	}
	t.Setenv("JWT_SECRET", "real-deployment-jwt-secret-value")
	if got, ok := ConfiguredJWTSecret(); !ok || got != "real-deployment-jwt-secret-value" {
		t.Fatalf("expected valid JWT_SECRET, got (%q, %v)", got, ok)
	}
}

func TestDeriveDomainKeySeparation(t *testing.T) {
	master := []byte("0123456789abcdef0123456789abcdef")
	k1 := DeriveDomainKey(master, "presign")
	k2 := DeriveDomainKey(master, "asynq")
	if len(k1) != 32 || len(k2) != 32 {
		t.Fatalf("expected 32-byte derived keys, got %d and %d", len(k1), len(k2))
	}
	if bytes.Equal(k1, k2) {
		t.Fatal("distinct domains must derive distinct subkeys")
	}
	if DeriveDomainKey(nil, "presign") != nil || DeriveDomainKey(master, "") != nil {
		t.Fatal("empty master or domain must return nil")
	}
}
