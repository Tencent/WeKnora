package service

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/golang-jwt/jwt/v5"
)

func TestSourceIDJWKSKeyContract(t *testing.T) {
	withOIDCSSRFWhitelist(t, "127.0.0.1")
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal("synthetic key generation failed")
	}
	for _, tc := range []struct {
		name         string
		change       func(*oidcJWK)
		duplicate    bool
		kid          interface{}
		wantAccepted bool
	}{
		{name: "RS256", kid: "rotation-a", wantAccepted: true},
		{
			name: "optional_algorithm", kid: "rotation-a",
			change: func(k *oidcJWK) { k.Alg = "" }, wantAccepted: true,
		},
		{name: "different_algorithm", kid: "rotation-a", change: func(k *oidcJWK) { k.Alg = "RS512" }},
		{
			name: "verify_operation", kid: "rotation-a",
			change: func(k *oidcJWK) { k.KeyOps = []string{"verify"} }, wantAccepted: true,
		},
		{
			name: "encryption_operation", kid: "rotation-a",
			change: func(k *oidcJWK) { k.KeyOps = []string{"encrypt"} },
		},
		{name: "empty_operations", kid: "rotation-a", change: func(k *oidcJWK) { k.KeyOps = []string{} }},
		{name: "duplicate_kid", kid: "rotation-a", duplicate: true},
		{name: "non_string_kid", kid: 1},
		{name: "null_kid", kid: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jwk := rsaJWK(key, "rotation-a")
			if tc.change != nil {
				tc.change(&jwk)
			}
			keys := []oidcJWK{jwk}
			if tc.duplicate {
				keys = append(keys, jwk)
			}
			server := jwksServerFromKeys(t, keys...)
			defer server.Close()
			cfg := oidcVerifyCfg(server.URL)
			cfg.SourceIDEnable = true
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, baseClaims(cfg.IssuerURL, cfg.ClientID))
			token.Header["kid"] = tc.kid
			raw, err := token.SignedString(key)
			if err != nil {
				t.Fatal("synthetic signing failed")
			}
			_, err = (&userService{}).verifyOIDCIDToken(context.Background(), cfg, raw)
			if (err == nil) != tc.wantAccepted {
				t.Fatal("unexpected signing key contract result")
			}
		})
	}
}

func TestSourceIDJWKSRotationUsesCurrentPublishedSet(t *testing.T) {
	withOIDCSSRFWhitelist(t, "127.0.0.1")
	oldKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal("synthetic key generation failed")
	}
	newKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal("synthetic key generation failed")
	}
	oldJWK, newJWK := rsaJWK(oldKey, "old"), rsaJWK(newKey, "new")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		keys := []oidcJWK{oldJWK, newJWK}
		if calls.Add(1) >= 3 {
			keys = []oidcJWK{newJWK}
		}
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(oidcJWKS{Keys: keys})
	}))
	defer server.Close()
	cfg := oidcVerifyCfg(server.URL)
	cfg.SourceIDEnable = true
	oldToken := signedIDToken(t, oldKey, "old", baseClaims(cfg.IssuerURL, cfg.ClientID))
	newToken := signedIDToken(t, newKey, "new", baseClaims(cfg.IssuerURL, cfg.ClientID))
	svc := &userService{}
	for i, tc := range []struct {
		raw      string
		accepted bool
	}{
		{oldToken, true}, {newToken, true}, {oldToken, false}, {newToken, true},
	} {
		_, err := svc.verifyOIDCIDToken(context.Background(), cfg, tc.raw)
		if (err == nil) != tc.accepted {
			t.Fatalf("unexpected rotation result at step %d", i)
		}
	}
	if calls.Load() != 4 {
		t.Fatal("verification cached keys or retried JWKS")
	}
}
