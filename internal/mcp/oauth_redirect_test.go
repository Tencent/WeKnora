package mcp

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateRedirectURIAcceptsOnlyThisDeploymentCallback(t *testing.T) {
	const origin = "https://app.example.com"
	cases := []struct {
		name    string
		raw     string
		origin  string
		extURL  string
		want    string
		wantErr bool
	}{
		{
			name:   "same-origin callback",
			raw:    "https://app.example.com/api/v1/mcp-oauth/callback",
			origin: origin,
			want:   "https://app.example.com/api/v1/mcp-oauth/callback",
		},
		{
			name:   "reverse-proxy prefix on same origin",
			raw:    "https://app.example.com/weknora/api/v1/mcp-oauth/callback",
			origin: origin,
			want:   "https://app.example.com/weknora/api/v1/mcp-oauth/callback",
		},
		{
			name:    "attacker host",
			raw:     "https://evil.example.net/api/v1/mcp-oauth/callback",
			origin:  origin,
			wantErr: true,
		},
		{
			name:    "dot-segment escapes the callback",
			raw:     "https://app.example.com/api/v1/mcp-oauth/callback/../steal",
			origin:  origin,
			wantErr: true,
		},
		{
			name:    "other endpoint on own host",
			raw:     "https://app.example.com/api/v1/auth/login",
			origin:  origin,
			wantErr: true,
		},
		{
			name:    "credentials in URL",
			raw:     "https://user:pass@app.example.com/api/v1/mcp-oauth/callback",
			origin:  origin,
			wantErr: true,
		},
		{
			name:    "query smuggled state",
			raw:     "https://app.example.com/api/v1/mcp-oauth/callback?x=1",
			origin:  origin,
			wantErr: true,
		},
		{
			name:    "fragment",
			raw:     "https://app.example.com/api/v1/mcp-oauth/callback#f",
			origin:  origin,
			wantErr: true,
		},
		{
			name:    "non-http scheme",
			raw:     "javascript:alert(1)//app.example.com/api/v1/mcp-oauth/callback",
			origin:  origin,
			wantErr: true,
		},
		{
			name:    "relative path",
			raw:     "/api/v1/mcp-oauth/callback",
			origin:  origin,
			wantErr: true,
		},
		{
			name:    "empty",
			raw:     "   ",
			origin:  origin,
			wantErr: true,
		},
		{
			name:    "no trust anchor",
			raw:     "https://app.example.com/api/v1/mcp-oauth/callback",
			wantErr: true,
		},
		{
			name:   "APP_EXTERNAL_URL wins over Origin",
			raw:    "https://weknora.example.com/api/v1/mcp-oauth/callback",
			origin: "https://spoofed.example.com",
			extURL: "https://weknora.example.com/",
			want:   "https://weknora.example.com/api/v1/mcp-oauth/callback",
		},
		{
			name:    "APP_EXTERNAL_URL rejects another origin",
			raw:     "https://spoofed.example.com/api/v1/mcp-oauth/callback",
			origin:  "https://spoofed.example.com",
			extURL:  "https://weknora.example.com",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("APP_EXTERNAL_URL", tc.extURL)
			got, err := ValidateRedirectURI(tc.raw, RedirectContext{Origin: tc.origin})
			if tc.wantErr {
				require.Error(t, err)
				require.Empty(t, got)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

// TestValidateRedirectURIRejectsInvalidCharacters guards the injection shapes:
// a raw CR/LF must never reach the authorization server, and a backslash must
// not be interpreted as a path separator by a downstream parser.
func TestValidateRedirectURIRejectsInvalidCharacters(t *testing.T) {
	t.Setenv("APP_EXTERNAL_URL", "https://app.example.com")
	origin := RedirectContext{Origin: "https://app.example.com"}
	for _, raw := range []string{
		"https://app.example.com/api/v1/mcp-oauth/callback\nX-Injected: y",
		"https://app.example.com/api/v1/mcp-oauth/callback\r\n",
		"https://app.example.com\\@evil.example.net/api/v1/mcp-oauth/callback",
	} {
		_, err := ValidateRedirectURI(raw, origin)
		require.Error(t, err, "%q must be rejected", raw)
	}
}
