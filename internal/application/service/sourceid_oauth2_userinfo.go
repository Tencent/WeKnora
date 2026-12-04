package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
)

func sidOAuth2UserInfoMode(c *config.OIDCAuthConfig) bool {
	return c != nil && c.EffectiveSourceIDValidationStrategy() == config.SourceIDOAuth2UserInfoValidation
}

// Only the direct, authenticated TLS code exchange may call this parser. An ID
// Token, if returned, is ignored entirely, including its subject and lifetime.
func sidOAuth2TokenResponse(data map[string]interface{}, tx *sidTLSAuthorization) (*oidcTokenResponse, error) {
	access, accessOK := data["access_token"].(string)
	kind, kindOK := data["token_type"].(string)
	if !accessOK || !kindOK || access == "" || len(access) > 16<<10 ||
		strings.TrimSpace(access) != access || !strings.EqualFold(kind, "Bearer") {
		return nil, errors.New("SID OAuth2 Bearer access token required")
	}
	// expires_in is recommended, not mandatory in OAuth2. If omitted, the access
	// token is usable only for this already bounded exchange and immediate live
	// UserInfo check. It is never stored, refreshed or used as a business session.
	expires := tx.expires
	if value, present := data["expires_in"]; present {
		number, ok := value.(json.Number)
		if !ok {
			return nil, errors.New("SID OAuth2 expires_in must be an integer")
		}
		seconds, err := number.Int64()
		if err != nil || seconds <= 0 {
			return nil, errors.New("SID OAuth2 expires_in invalid")
		}
		// Compare first, so an unusually large provider lifetime cannot overflow
		// time.Duration. A response can only shorten the transaction capability.
		remaining := time.Until(expires)
		if seconds <= int64(remaining/time.Second) {
			expires = time.Now().Add(time.Duration(seconds) * time.Second)
		}
	}
	proof := &sidTLSReceipt{
		authorization: tx,
		idHash:        sha256.Sum256(nil), accessHash: sha256.Sum256([]byte(access)),
		accessExpires: expires,
	}
	return &oidcTokenResponse{AccessToken: access, TokenType: kind, sidTLSProof: proof}, nil
}

func (s *userService) resolveSIDOAuth2UserInfo(
	ctx context.Context, c *config.OIDCAuthConfig, response *oidcTokenResponse,
) (info *types.OIDCUserInfo, resultErr error) {
	if _, err := s.checkSIDTLSReceipt(ctx, c, response, true); err != nil {
		return nil, err
	}
	client, err := s.sidTLSHTTPClient(c.UserInfoEndpoint, "userinfo")
	if err != nil {
		return nil, err
	}
	started := time.Now()
	defer func() { SourceIDDiagnosticStage(ctx, "userinfo", started, resultErr) }()
	profile, err := s.fetchOIDCUserInfoWithClient(
		ctx, c.UserInfoEndpoint, response.AccessToken, c.UserInfoTransport, client,
	)
	if err != nil {
		return nil, errors.New("SID OAuth2 trusted UserInfo unavailable")
	}
	// A slow UserInfo response must not resurrect an expired exchange capability.
	if _, err = s.checkSIDTLSReceipt(ctx, c, response, false); err != nil {
		return nil, err
	}
	subject, ok := profile["sub"].(string)
	if !ok || subject == "" || subject != strings.TrimSpace(subject) || len(subject) > 255 {
		return nil, errors.New("SID OAuth2 UserInfo subject invalid")
	}
	claims := map[string]interface{}{"sub": subject}
	for key, value := range profile {
		if !sidTLSSecurityClaim(key) {
			claims[key] = value
		}
	}
	// No ID Token claims or JWT validation flags are merged or manufactured.
	info = &types.OIDCUserInfo{Subject: subject, Claims: claims}
	info.Username = extractClaimAsString(claims, c.UserInfoMapping.Username)
	info.Email = extractClaimAsString(claims, c.UserInfoMapping.Email)
	if info.Username == "" {
		info.Username = extractClaimAsString(claims, "preferred_username")
	}
	if info.Username == "" {
		info.Username = extractClaimAsString(claims, "name")
	}
	if info.Username == "" && info.Email != "" {
		info.Username = strings.Split(info.Email, "@")[0]
	}
	return info, nil
}
