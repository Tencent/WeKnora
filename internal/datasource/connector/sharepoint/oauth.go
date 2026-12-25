package sharepoint

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/utils"
)

const (
	// DelegatedMode identifies Microsoft account credentials.
	DelegatedMode     = datasource.SharePointDelegatedMode
	oauthCallbackPath = "/api/v1/datasource/sharepoint-oauth/callback"
)

// normalizeScope / resolveScope delegate to the datasource package so the
// handler DTO layer and the connector share one source of truth for the
// selectable delegated scopes.
func normalizeScope(raw string) string { return datasource.NormalizeSharePointDelegatedScope(raw) }

func resolveScope(mode string) (string, bool) { return datasource.SharePointScopeForMode(mode) }

// ErrReauthorize means that automatic retries cannot restore authorization.
var ErrReauthorize = datasource.ErrReauthorize

type oauthApp struct {
	tenant, id, secret string
}

// delegatedApp reports the deployment-level Entra app registration used for the
// delegated (Microsoft account) flow. The redirect URI is NOT part of it: it is
// derived from the origin of the request that starts the flow (see
// resolveRedirect), so changing the WeKnora domain or port does not require
// editing SHAREPOINT_OAUTH_* or restarting the server.
func delegatedApp() (oauthApp, bool) {
	app := oauthApp{
		tenant: os.Getenv("SHAREPOINT_OAUTH_TENANT_ID"),
		id:     os.Getenv("SHAREPOINT_OAUTH_CLIENT_ID"),
		secret: os.Getenv("SHAREPOINT_OAUTH_CLIENT_SECRET"),
	}
	return app, guid.MatchString(app.tenant) && guid.MatchString(app.id) && app.secret != ""
}

// DelegatedAvailable reports whether the server has an OAuth registration.
func DelegatedAvailable() bool {
	_, ok := delegatedApp()
	return ok
}

// resolveRedirect returns the redirect URI to send to Entra: the caller's
// origin (optionally carrying a deployment sub-path prefix) plus the fixed
// callback path. Nothing is configurable here — changing the WeKnora domain or
// port only needs a matching entry in the Entra app registration.
func resolveRedirect(origin string) (string, error) {
	base, err := parseOrigin(origin)
	if err != nil {
		return "", err
	}
	if !frontendBaseMatches(base) {
		return "", datasource.ErrInvalidConfig
	}
	redirect := base + oauthCallbackPath
	if !validRedirect(redirect) {
		return "", datasource.ErrInvalidConfig
	}
	return redirect, nil
}

// parseOrigin accepts scheme://host[:port][/base-path] with an optional
// trailing slash: https anywhere, http only on loopback for local development.
// The optional base path supports sub-path deployments (e.g. /weknora).
func parseOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Opaque != "" || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(u.Path, "..") {
		return "", datasource.ErrInvalidConfig
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return "", datasource.ErrInvalidConfig
		}
	default:
		return "", datasource.ErrInvalidConfig
	}
	return scheme + "://" + u.Host + strings.TrimRight(u.Path, "/"), nil
}

// frontendBaseMatches enforces FRONTEND_BASE_URL (when configured) against the
// caller-supplied origin so a deployment cannot be pointed at another origin.
func frontendBaseMatches(originBase string) bool {
	raw := strings.TrimSpace(os.Getenv("FRONTEND_BASE_URL"))
	if raw == "" {
		return true
	}
	base, err := parseOrigin(raw)
	if err != nil {
		return false
	}
	expected, _ := url.Parse(base)
	actual, err := url.Parse(originBase)
	return err == nil && expected != nil && strings.EqualFold(expected.Host, actual.Host) &&
		expected.Scheme == actual.Scheme && expected.Path == actual.Path
}

func validRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return false
		}
	default:
		return false
	}
	return strings.HasSuffix(u.Path, oauthCallbackPath)
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func authority(tenant string) string {
	return "https://login.microsoftonline.com/" + tenant + "/oauth2/v2.0/"
}

type oauthFlow struct {
	Tenant                 uint64
	User, KB, Source, Site string
	State, Verifier        string
	Redirect               string
	Scope                  string
	Issued                 int64
}

// Authorization is the short-lived response given to the authenticated editor.
type Authorization struct {
	URL    string `json:"url"`
	State  string `json:"state"`
	Ticket string `json:"ticket"`
}

// BeginAuthorization prepares a tenant-bound PKCE challenge.
func BeginAuthorization(tenant uint64, user, kb, source, site, origin, scopeMode string) (Authorization, error) {
	app, ok := delegatedApp()
	if !ok || !datasource.SharePointEnabled(tenant) || user == "" || kb == "" {
		return Authorization{}, datasource.ErrInvalidConfig
	}
	redirect, err := resolveRedirect(origin)
	if err != nil {
		return Authorization{}, err
	}
	scope, ok := resolveScope(scopeMode)
	if !ok {
		return Authorization{}, datasource.ErrInvalidConfig
	}
	siteURL, err := parseSiteURL(site)
	if err != nil {
		return Authorization{}, err
	}
	state, verifier := rand.Text(), rand.Text()+rand.Text()
	flow := oauthFlow{
		Tenant: tenant, User: user, KB: kb, Source: source, Site: siteURL.String(),
		State: state, Verifier: verifier, Redirect: redirect, Scope: scope, Issued: time.Now().Unix(),
	}
	raw, err := json.Marshal(flow)
	if err != nil {
		return Authorization{}, err
	}
	ticket, err := utils.EncryptAESGCMAlways("sharepoint-oauth:"+string(raw), utils.GetAESKey())
	if err != nil {
		return Authorization{}, err
	}
	hash := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"client_id": {app.id}, "response_type": {"code"}, "response_mode": {"fragment"},
		"redirect_uri": {redirect}, "scope": {scope}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])}, "code_challenge_method": {"S256"},
		"prompt": {"select_account"},
	}
	return Authorization{URL: authority(app.tenant) + "authorize?" + query.Encode(), State: state, Ticket: ticket}, nil
}

// FinishAuthorization checks the original binding before exchanging the code.
func FinishAuthorization(
	ctx context.Context, tenant uint64, user, kb, source, state, ticket, code string,
) (map[string]any, error) {
	return NewConnector().finishAuthorization(ctx, tenant, user, kb, source, state, ticket, code)
}

func (co *Connector) finishAuthorization(
	ctx context.Context, tenant uint64, user, kb, source, state, ticket, code string,
) (map[string]any, error) {
	app, ok := delegatedApp()
	if !ok || !datasource.SharePointEnabled(tenant) || user == "" || code == "" ||
		len(code) > 16384 || len(ticket) > 16384 {
		return nil, datasource.ErrInvalidConfig
	}
	plain, err := utils.DecryptAESGCM(ticket, utils.GetAESKey())
	var flow oauthFlow
	payload, ok := strings.CutPrefix(plain, "sharepoint-oauth:")
	if err != nil || !ok || json.Unmarshal([]byte(payload), &flow) != nil ||
		flow.Tenant != tenant || flow.User != user || flow.KB != kb || flow.Source != source ||
		flow.State != state || state == "" || !validRedirect(flow.Redirect) || normalizeScope(flow.Scope) == "" ||
		time.Since(time.Unix(flow.Issued, 0)) > 10*time.Minute ||
		time.Unix(flow.Issued, 0).After(time.Now()) {
		return nil, datasource.ErrInvalidConfig
	}
	client := co.newHTTPClient()
	defer client.CloseIdleConnections()
	scope := normalizeScope(flow.Scope)
	token, err := exchangeDelegated(ctx, client, app, scope, url.Values{
		"grant_type": {"authorization_code"}, "code": {code},
		"code_verifier": {flow.Verifier}, "redirect_uri": {flow.Redirect},
	})
	if err != nil {
		return nil, err
	}
	if token.Refresh == "" {
		return nil, ErrReauthorize
	}
	return map[string]any{
		"auth_mode": DelegatedMode, "tenant_id": app.tenant, "client_id": app.id,
		"site_url": flow.Site, "refresh_token": token.Refresh, "scope": scope,
	}, nil
}

type delegatedToken struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Error   string `json:"error"`
}

func exchangeDelegated(
	ctx context.Context, client *http.Client, app oauthApp, scope string, form url.Values,
) (delegatedToken, error) {
	if normalizeScope(scope) == "" {
		scope = datasource.DefaultSharePointDelegatedScope
	}
	form.Set("client_id", app.id)
	form.Set("client_secret", app.secret)
	form.Set("scope", scope)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, authority(app.tenant)+"token",
		strings.NewReader(form.Encode()))
	if err != nil {
		return delegatedToken{}, datasource.ErrInvalidConfig
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return delegatedToken{}, ctx.Err()
		}
		return delegatedToken{}, fmt.Errorf("%w: token request failed", datasource.ErrSharePointTransient)
	}
	defer func() { _ = response.Body.Close() }()
	var token delegatedToken
	if response.StatusCode == 429 || response.StatusCode == 503 {
		return delegatedToken{}, datasource.ErrRateLimited
	}
	// Classify outages before decoding the body. Gateways may return HTML.
	if response.StatusCode >= 500 && response.StatusCode < 600 {
		return delegatedToken{}, fmt.Errorf("%w: token endpoint HTTP %d", datasource.ErrSharePointTransient, response.StatusCode)
	}
	if readJSON(response.Body, &token) != nil {
		return delegatedToken{}, datasource.ErrFetchFailed
	}
	if response.StatusCode == 400 {
		switch token.Error {
		case "invalid_grant", "interaction_required", "consent_required":
			return delegatedToken{}, ErrReauthorize
		}
	}
	if response.StatusCode != 200 || token.Access == "" {
		return delegatedToken{}, datasource.ErrInvalidCredentials
	}
	return token, nil
}
