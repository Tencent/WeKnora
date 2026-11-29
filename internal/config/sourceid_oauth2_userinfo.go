package config

import (
	"errors"
	"strings"
)

// SourceIDOAuth2UserInfoValidation selects the explicit SID OAuth2 profile contract.
// This mode never treats an ID Token as authenticated identity evidence.
const SourceIDOAuth2UserInfoValidation = "oauth2_code_userinfo"

// ValidateSIDOAuth2UserInfoPolicy checks the independently approved production
// OAuth2 contract. It neither renews nor changes the legacy TLS ID Token policy.
func (c *OIDCAuthConfig) ValidateSIDOAuth2UserInfoPolicy() error {
	if c.EffectiveSourceIDValidationStrategy() != SourceIDOAuth2UserInfoValidation ||
		!c.Enable || !c.SourceIDEnable || c.SourceIDProtocolOnly || !c.SourceIDContractConfirmed ||
		!c.SourceIDOAuth2UserInfoConfirmed || strings.TrimSpace(c.SourceIDOAuth2UserInfoPolicyRef) == "" ||
		len(c.SourceIDOAuth2UserInfoPolicyRef) > 128 {
		return errors.New("SID OAuth2 UserInfo policy confirmation required")
	}
	if c.IssuerURL != SourceIDPinnedIssuer || c.RedirectURI != SourceIDHTTPCallback ||
		strings.TrimSpace(c.ClientID) == "" || strings.TrimSpace(c.ClientSecret) == "" ||
		c.ClientAuthMethod != "client_secret_basic" || c.SourceIDClaimsSource != "userinfo" ||
		c.EffectiveSourceIDSessionMode() != "local_approved" ||
		c.SourceIDAdmissionMode != "oidc_sso_approved" ||
		c.SourceIDForceReauthPromptLogin || c.SourceIDLocalRefreshEnable {
		return errors.New("SID OAuth2 UserInfo deployment contract invalid")
	}
	if c.DiscoveryURL != "" &&
		c.DiscoveryURL != SourceIDPinnedIssuer+"/oidc/.well-known/openid-configuration" {
		return errors.New("SID OAuth2 discovery contract invalid")
	}
	for _, pair := range [][2]string{
		{c.AuthorizationEndpoint, "/oidc/authorize"},
		{c.TokenEndpoint, "/oidc/accessToken"},
		{c.UserInfoEndpoint, "/oidc/profile"},
	} {
		if pair[0] != "" && pair[0] != SourceIDPinnedIssuer+pair[1] {
			return errors.New("SID OAuth2 endpoint contract invalid")
		}
	}
	if c.UserInfoTransport != "" && c.UserInfoTransport != "bearer_get" {
		return errors.New("SID OAuth2 UserInfo requires Bearer HTTPS GET")
	}
	return nil
}
