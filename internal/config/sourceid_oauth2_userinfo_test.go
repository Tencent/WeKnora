package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func oauth2UserInfoConfig() *OIDCAuthConfig {
	c := tlsUserInfoConfig()
	c.SourceIDValidationStrategy = SourceIDOAuth2UserInfoValidation
	c.SourceIDOAuth2UserInfoConfirmed = true
	c.SourceIDOAuth2UserInfoPolicyRef = "synthetic-oauth2-policy"
	c.SourceIDSessionMode = "local_approved"
	c.SourceIDAdmissionMode = "oidc_sso_approved"
	c.DiscoveryURL = SourceIDPinnedIssuer + "/oidc/.well-known/openid-configuration"
	c.SourceIDTLSUserInfoExpiresAt = time.Now().Add(-time.Hour).Format(time.RFC3339)
	return c
}

func TestSourceIDOAuth2PolicyIsExplicitAndIndependent(t *testing.T) {
	c := oauth2UserInfoConfig()
	originalDeadline := c.SourceIDTLSUserInfoExpiresAt
	require.NoError(t, ValidateOIDCProviderConfig(c))
	require.Equal(t, originalDeadline, c.SourceIDTLSUserInfoExpiresAt)
	c.SourceIDValidationStrategy = SourceIDTLSUserInfoValidation
	require.Error(t, ValidateOIDCProviderConfig(c), "the old approval remains expired")
	for _, change := range []func(*OIDCAuthConfig){
		func(c *OIDCAuthConfig) { c.SourceIDOAuth2UserInfoConfirmed = false },
		func(c *OIDCAuthConfig) { c.SourceIDOAuth2UserInfoPolicyRef = "" },
		func(c *OIDCAuthConfig) { c.TokenEndpoint = "http://sid.ruijie.com.cn/oidc/accessToken" },
		func(c *OIDCAuthConfig) { c.UserInfoEndpoint = "https://untrusted.invalid/profile" },
		func(c *OIDCAuthConfig) { c.SourceIDClaimsSource = "id_token" },
		func(c *OIDCAuthConfig) { c.UserInfoTransport = "form_post" },
		func(c *OIDCAuthConfig) { c.SourceIDForceReauthPromptLogin = true },
		func(c *OIDCAuthConfig) { c.SourceIDLocalRefreshEnable = true },
	} {
		candidate := oauth2UserInfoConfig()
		change(candidate)
		require.Error(t, ValidateOIDCProviderConfig(candidate))
	}
}
