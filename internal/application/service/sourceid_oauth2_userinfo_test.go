package service

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/golang-jwt/jwt/v5"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

func newSIDOAuth2Fixture(t *testing.T) *sidTLSFixture {
	t.Helper()
	f := newSIDTLSFixture(t)
	c := f.s.config.OIDCAuth
	c.SourceIDValidationStrategy = config.SourceIDOAuth2UserInfoValidation
	c.SourceIDOAuth2UserInfoConfirmed = true
	c.SourceIDOAuth2UserInfoPolicyRef = "synthetic-oauth2-profile-contract"
	// The independent OAuth2 mode must not extend or depend on this old expiry.
	c.SourceIDTLSUserInfoExpiresAt = time.Now().Add(-time.Hour).Format(time.RFC3339)
	f.tokenEdit = func(data map[string]interface{}) { delete(data, "id_token") }
	return f
}

func TestSourceIDOAuth2UserInfoAccessOnlyLifecycle(t *testing.T) {
	f := newSIDOAuth2Fixture(t)
	for _, code := range []string{"synthetic-first", "synthetic-repeat"} {
		ctx, _ := f.begin(t, code)
		response, err := f.s.LoginWithOIDC(
			ctx, code, f.s.config.OIDCAuth.RedirectURI, types.TenantProvisioningTenantless,
		)
		require.NoError(t, err)
		require.True(t, response.Success)
		require.Equal(t, f.uid, response.User.ID)
		require.False(t, response.User.IsSystemAdmin)
		require.False(t, response.User.CanAccessAllTenants)
		require.Empty(t, response.RefreshToken)
		_, _, err = f.s.ValidateToken(context.Background(), response.Token)
		require.NoError(t, err)
		require.NoError(t, f.s.Logout(context.Background(), response.Token))
		_, _, err = f.s.ValidateToken(context.Background(), response.Token)
		require.Error(t, err)
	}
	require.EqualValues(t, 2, f.tokenCalls.Load())
	require.EqualValues(t, 2, f.profileCalls.Load())
	var users, bindings int64
	require.NoError(t, f.db.Model(&types.User{}).Count(&users).Error)
	require.NoError(t, f.db.Model(&types.ExternalIdentity{}).Count(&bindings).Error)
	require.EqualValues(t, 1, users)
	require.EqualValues(t, 1, bindings)
}

func TestSourceIDOAuth2UserInfoIgnoresIDTokenCompletely(t *testing.T) {
	f := newSIDOAuth2Fixture(t)
	f.tokenEdit = func(data map[string]interface{}) {
		data["id_token"] = unsignedJWT(jwt.MapClaims{
			"sub": "forged-subject", "email": "forged@example.invalid", "exp": 0,
			"attributes": map[string]string{"RJGH": "forged-employee"},
		})
	}
	ctx, _ := f.begin(t, "synthetic-forged-id")
	cfg, err := f.s.getOIDCConfig(ctx)
	require.NoError(t, err)
	response, err := f.s.exchangeOIDCCode(ctx, cfg, "synthetic-forged-id", cfg.RedirectURI)
	require.NoError(t, err)
	require.Empty(t, response.IDToken, "ID Token must not survive the OAuth2 exchange parser")
	info, err := f.s.resolveOIDCUserInfo(ctx, cfg, response)
	require.NoError(t, err)
	require.Equal(t, f.info.Subject, info.Subject)
	require.Equal(t, f.info.Email, info.Email)
	require.NotContains(t, info.Claims, "exp")
	require.NotContains(t, info.Claims, "nonce")
	require.Equal(t, f.info.Claims["attributes"], info.Claims["attributes"])
}

func TestSourceIDOAuth2UserInfoFailureDoesNotWriteBusinessRows(t *testing.T) {
	for _, tc := range []struct {
		name  string
		apply func(*sidTLSFixture)
	}{
		{"missing_sub", func(f *sidTLSFixture) {
			f.profileEdit = func(p map[string]interface{}) { delete(p, "sub") }
		}},
		{"numeric_sub", func(f *sidTLSFixture) {
			f.profileEdit = func(p map[string]interface{}) { p["sub"] = 1 }
		}},
		{"missing_employee", func(f *sidTLSFixture) {
			f.profileEdit = func(p map[string]interface{}) { delete(p, "attributes") }
		}},
		{"userinfo_redirect", func(f *sidTLSFixture) { f.profileStatus = http.StatusFound }},
		{"userinfo_expired_token", func(f *sidTLSFixture) { f.profileStatus = http.StatusUnauthorized }},
		{"token_redirect", func(f *sidTLSFixture) { f.tokenStatus = http.StatusFound }},
		{"negative_expiry", func(f *sidTLSFixture) {
			f.tokenEdit = func(p map[string]interface{}) { p["expires_in"] = -1 }
		}},
		{"string_expiry", func(f *sidTLSFixture) {
			f.tokenEdit = func(p map[string]interface{}) { p["expires_in"] = "60" }
		}},
		{"expiry_during_userinfo", func(f *sidTLSFixture) {
			f.tokenEdit = func(p map[string]interface{}) { p["expires_in"] = 1 }
			f.profileDelay = 1100 * time.Millisecond
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSIDOAuth2Fixture(t)
			tc.apply(f)
			before := sidTLSBusinessCounts(t, f.db)
			ctx, _ := f.begin(t, "synthetic-negative")
			_, err := f.s.LoginWithOIDC(
				ctx, "synthetic-negative", f.s.config.OIDCAuth.RedirectURI,
				types.TenantProvisioningTenantless,
			)
			require.Error(t, err)
			require.Equal(t, before, sidTLSBusinessCounts(t, f.db))
			require.EqualValues(t, 1, f.tokenCalls.Load(), "never retry code exchange")
		})
	}
}

func TestSourceIDOAuth2ExplicitSwitchPreservesExistingAccess(t *testing.T) {
	f := newSIDTLSFixture(t)
	ctx, _ := f.begin(t, "synthetic-legacy-session")
	response, err := f.s.LoginWithOIDC(
		ctx, "synthetic-legacy-session", f.s.config.OIDCAuth.RedirectURI, types.TenantProvisioningTenantless,
	)
	require.NoError(t, err)
	c := f.s.config.OIDCAuth
	c.SourceIDValidationStrategy = config.SourceIDOAuth2UserInfoValidation
	c.SourceIDOAuth2UserInfoConfirmed = true
	c.SourceIDOAuth2UserInfoPolicyRef = "synthetic-mode-switch"
	c.SourceIDTLSUserInfoExpiresAt = time.Now().Add(-time.Hour).Format(time.RFC3339)
	_, _, err = f.s.ValidateToken(context.Background(), response.Token)
	require.NoError(t, err, "an explicit provider mode change must preserve a valid existing local session")
	require.NoError(t, f.s.Logout(context.Background(), response.Token))
	_, _, err = f.s.ValidateToken(context.Background(), response.Token)
	require.Error(t, err)
}

func TestSourceIDOAuth2UserInfoStateCodeReceiptAndBinding(t *testing.T) {
	f := newSIDOAuth2Fixture(t)
	ctx, state := f.begin(t, "synthetic-once")
	_, err := f.s.PrepareOIDCCallback(context.Background(), state)
	require.Error(t, err, "state is durably consumed")
	cfg, err := f.s.getOIDCConfig(ctx)
	require.NoError(t, err)
	response, err := f.s.exchangeOIDCCode(ctx, cfg, "synthetic-once", cfg.RedirectURI)
	require.NoError(t, err)
	_, err = f.s.resolveOIDCUserInfo(context.Background(), cfg, response)
	require.Error(t, err, "a Token response without the local consumed transaction is not trusted")
	_, err = f.s.resolveOIDCUserInfo(ctx, cfg, response)
	require.NoError(t, err)
	_, err = f.s.resolveOIDCUserInfo(ctx, cfg, response)
	require.Error(t, err, "receipt is single use")
	other, _ := f.begin(t, "synthetic-other")
	_, err = f.s.exchangeOIDCCode(other, cfg, "synthetic-once", cfg.RedirectURI)
	require.Error(t, err, "a fresh state must not enable a second exchange of the same code")
	require.EqualValues(t, 1, f.tokenCalls.Load())
}

func TestSourceIDOAuth2UserInfoRejectsConflictingExistingSubject(t *testing.T) {
	f := newSIDOAuth2Fixture(t)
	ctx, _ := f.begin(t, "synthetic-bind")
	response, err := f.s.LoginWithOIDC(
		ctx, "synthetic-bind", f.s.config.OIDCAuth.RedirectURI, types.TenantProvisioningTenantless,
	)
	require.NoError(t, err)
	require.NoError(t, f.s.Logout(context.Background(), response.Token))
	before := sidTLSBusinessCounts(t, f.db)
	f.profileEdit = func(profile map[string]interface{}) { profile["sub"] = "another-subject" }
	ctx, _ = f.begin(t, "synthetic-conflict")
	_, err = f.s.LoginWithOIDC(
		ctx, "synthetic-conflict", f.s.config.OIDCAuth.RedirectURI, types.TenantProvisioningTenantless,
	)
	require.Error(t, err)
	require.Equal(t, before, sidTLSBusinessCounts(t, f.db))
}

func TestSourceIDOAuth2UserInfoRejectsUnverifiedTLS(t *testing.T) {
	f := newSIDOAuth2Fixture(t)
	transport, ok := f.s.protocolClient.Transport.(*http.Transport)
	require.True(t, ok)
	bad := transport.Clone()
	bad.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // Rejection fixture only.
	f.s.protocolClient = &http.Client{Transport: bad}
	t.Cleanup(bad.CloseIdleConnections)
	before := sidTLSBusinessCounts(t, f.db)
	ctx, _ := f.begin(t, "synthetic-unverified-tls")
	_, err := f.s.LoginWithOIDC(
		ctx, "synthetic-unverified-tls", f.s.config.OIDCAuth.RedirectURI, types.TenantProvisioningTenantless,
	)
	require.Error(t, err)
	require.EqualValues(t, 0, f.tokenCalls.Load())
	require.Equal(t, before, sidTLSBusinessCounts(t, f.db))
}

func TestSourceIDOAuth2UserInfoDiagnosticsRejectMissingSubject(t *testing.T) {
	f := newSIDOAuth2Fixture(t)
	f.profileEdit = func(profile map[string]interface{}) { delete(profile, "sub") }
	ctx, _ := f.begin(t, "synthetic-diagnostic")
	var output bytes.Buffer
	log := logrus.New()
	log.SetFormatter(&logrus.JSONFormatter{})
	log.SetOutput(&output)
	ctx = context.WithValue(ctx, types.LoggerContextKey, logrus.NewEntry(log))
	ctx = NewSourceIDDiagnosticContext(ctx, true)
	cfg, err := f.s.getOIDCConfig(ctx)
	require.NoError(t, err)
	response, err := f.s.exchangeOIDCCode(ctx, cfg, "synthetic-diagnostic", cfg.RedirectURI)
	require.NoError(t, err)
	_, err = f.s.resolveOIDCUserInfo(ctx, cfg, response)
	require.Error(t, err)
	found := false
	for _, line := range bytes.Split(output.Bytes(), []byte{'\n'}) {
		var outer map[string]interface{}
		if json.Unmarshal(line, &outer) != nil {
			continue
		}
		message, _ := outer["msg"].(string)
		var event struct {
			Event string `json:"event"`
			Stage string `json:"stage"`
			Pass  bool   `json:"pass"`
		}
		if json.Unmarshal([]byte(message), &event) == nil && event.Event == "sourceid_stage" &&
			event.Stage == "userinfo" {
			found = true
			require.False(t, event.Pass, "HTTP200 with no identity must not be reported as UserInfo PASS")
		}
	}
	require.True(t, found)
	require.NotContains(t, output.String(), "synthetic-access-token")
}
