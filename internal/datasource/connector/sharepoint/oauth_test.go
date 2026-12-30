package sharepoint

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestSharePointDelegatedTokenErrors(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   error
	}{
		{500, `{"error":"server_error","error_description":"sensitive"}`, datasource.ErrSharePointTransient},
		{502, "<html>Bad gateway</html>", datasource.ErrSharePointTransient},
		{504, `{"error":"temporarily_unavailable"}`, datasource.ErrSharePointTransient},
		{529, "", datasource.ErrSharePointTransient},
		{429, "", datasource.ErrRateLimited},
		{503, `{"error":"server_error"}`, datasource.ErrRateLimited},
		{400, `{"error":"invalid_grant"}`, ErrReauthorize},
		{400, `{"error":"interaction_required"}`, ErrReauthorize},
		{400, `{"error":"consent_required"}`, ErrReauthorize},
		{400, `{"error":"invalid_client"}`, datasource.ErrInvalidCredentials},
	} {
		t.Run(fmt.Sprintf("%d/%s", tc.status, tc.body), func(t *testing.T) {
			client := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
				return testResponse(tc.status, tc.body), nil
			})}
			_, err := exchangeDelegated(t.Context(), client, oauthApp{tenant: "test"}, "",
				url.Values{"grant_type": {"refresh_token"}})
			require.ErrorIs(t, err, tc.want)
			require.NotContains(t, err.Error(), "sensitive")
			if tc.want == datasource.ErrSharePointTransient {
				require.ErrorIs(t, err, datasource.ErrFetchFailed)
				require.NotErrorIs(t, err, datasource.ErrInvalidCredentials)
			}
		})
	}
}

func TestSharePointOAuthExchangeAndRefresh(t *testing.T) {
	const tenant = "12345678-1234-1234-1234-123456789abc"
	const site = "example.sharepoint.com"
	const redirect = "https://kb.example.com/weknora/api/v1/datasource/sharepoint-oauth/callback"
	t.Setenv("SHAREPOINT_OAUTH_TENANT_ID", tenant)
	t.Setenv("SHAREPOINT_OAUTH_CLIENT_ID", tenant)
	t.Setenv("SHAREPOINT_OAUTH_CLIENT_SECRET", "server-app-secret")
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))

	flow, err := BeginAuthorization(7, "admin", "kb", "", "https://"+site+"/sites/demo/",
		"https://kb.example.com/weknora", "")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(flow.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != "login.microsoftonline.com" || q.Get("response_mode") != "fragment" ||
		q.Get("state") != flow.State || q.Get("redirect_uri") != redirect || q.Get("code_challenge_method") != "S256" ||
		strings.Contains(flow.URL, flow.Ticket) || strings.Contains(flow.URL, "server-app-secret") {
		t.Fatal("authorization request is incomplete or exposes secrets")
	}

	co := NewConnector()
	var exchanges int
	revoked := false
	co.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		status := 200
		var body string
		switch r.URL.Host {
		case "login.microsoftonline.com":
			exchanges++
			if r.URL.String() != authority(tenant)+"token" || r.FormValue("client_secret") != "server-app-secret" {
				t.Fatal("wrong token endpoint or app credentials")
			}
			switch r.FormValue("grant_type") {
			case "authorization_code":
				hash := sha256.Sum256([]byte(r.FormValue("code_verifier")))
				if q.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(hash[:]) ||
					r.FormValue("redirect_uri") != redirect || r.FormValue("code") != "fixture-code" {
					t.Fatal("PKCE or redirect mismatch")
				}
				body = `{"access_token":"delegated","refresh_token":"refresh-first"}`
			case "refresh_token":
				if r.FormValue("refresh_token") != "refresh-first" {
					t.Fatal("wrong refresh token")
				}
				body = `{"access_token":"delegated","refresh_token":"refresh-second"}`
				if revoked {
					status = 400
					body = `{"error":"invalid_grant","error_description":"sensitive provider details"}`
				}
			default:
				t.Fatal("unexpected grant")
			}
		case "graph.microsoft.com":
			if r.Header.Get("Authorization") != "Bearer delegated" {
				t.Fatal("missing delegated authorization")
			}
			switch r.URL.Path {
			case "/v1.0/me/drive":
				body = `{"id":"personal","webUrl":"https://example.sharepoint.com/personal/alex/Documents"}`
			case "/v1.0/sites/" + site + ":/sites/demo":
				body = fmt.Sprintf(`{"id":"%s,%s,%s"}`, site, tenant, tenant)
			case "/v1.0/sites/" + site + "," + tenant + "," + tenant + "/drives":
				body = `{"value":[{"id":"d","name":"Documents"}]}`
			default:
				t.Fatal("unexpected Graph request")
			}
		default:
			t.Fatal("unexpected host")
		}
		return testResponse(status, body), nil
	})

	for _, bad := range []struct{ user, kb, source, state, ticket string }{
		{"other", "kb", "", flow.State, flow.Ticket},
		{"admin", "other", "", flow.State, flow.Ticket},
		{"admin", "kb", "another-source", flow.State, flow.Ticket},
		{"admin", "kb", "", "wrong-state", flow.Ticket},
		{"admin", "kb", "", flow.State, flow.Ticket + "tampered"},
	} {
		_, err = co.finishAuthorization(ctx, 7, bad.user, bad.kb, bad.source, bad.state, bad.ticket, "fixture-code")
		if !errors.Is(err, datasource.ErrInvalidConfig) || exchanges != 0 {
			t.Fatal("unbound authorization was accepted")
		}
	}
	credentials, err := co.finishAuthorization(ctx, 7, "admin", "kb", "", flow.State, flow.Ticket, "fixture-code")
	if err != nil {
		t.Fatal(err)
	}
	if credentials["client_secret"] != nil || credentials["access_token"] != nil {
		t.Fatal("unnecessary secrets persisted")
	}
	candidate := &types.DataSourceConfig{
		Type: types.ConnectorTypeSharePoint, Credentials: credentials,
		Settings: datasource.SharePointSettingsMirror(credentials),
	}
	blob, err := candidate.ToJSON()
	if err != nil {
		t.Fatal(err)
	}
	row := types.DataSource{Type: types.ConnectorTypeSharePoint, Config: blob}
	cfg, err := row.ParseConfig()
	if err != nil || len(cfg.Settings) != 0 {
		t.Fatal("display fields leaked into sync settings", err)
	}
	var saved bool
	cfg.SaveRefreshToken = func(_ context.Context, previous, next string) error {
		saved = previous == "refresh-first" && next == "refresh-second"
		return nil
	}
	if err = co.ValidateCredentials(ctx, cfg); err != nil || !saved {
		t.Fatalf("rotation was not saved: %v", err)
	}
	cfg.Credentials["scope"], _ = resolveScope("files")
	cfg.Credentials["site_url"] = "https://example.sharepoint.com/personal/alex"
	roots, err := co.ListResources(ctx, cfg, "")
	if err != nil || len(roots) != 1 || roots[0].ExternalID != "personal" {
		t.Fatal("personal drive resolution", err)
	}
	cfg.Credentials["site_url"] = "https://example.sharepoint.com/personal/someoneelse"
	if err = co.ValidateCredentials(ctx, cfg); !errors.Is(err, datasource.ErrInvalidConfig) {
		t.Fatal("foreign drive", err)
	}
	revoked = true
	if err = co.ValidateCredentials(ctx, cfg); !errors.Is(err, ErrReauthorize) ||
		strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("expected sanitized reconnect error: %v", err)
	}
}

func TestSharePointRedirectDerivedFromOrigin(t *testing.T) {
	const tenant = "12345678-1234-1234-1234-123456789abc"
	const site = "https://example.sharepoint.com/sites/demo"
	t.Setenv("SHAREPOINT_OAUTH_TENANT_ID", tenant)
	t.Setenv("SHAREPOINT_OAUTH_CLIENT_ID", tenant)
	t.Setenv("SHAREPOINT_OAUTH_CLIENT_SECRET", "server-app-secret")
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))

	if !DelegatedAvailable() {
		t.Fatal("delegated flow must be available with only tenant/client/secret configured")
	}

	cases := []struct {
		origin   string
		redirect string
		ok       bool
	}{
		{
			origin:   "https://kb.example.com",
			redirect: "https://kb.example.com" + oauthCallbackPath, ok: true,
		},
		{
			origin:   "https://kb.example.com:8443/",
			redirect: "https://kb.example.com:8443" + oauthCallbackPath, ok: true,
		},
		{
			origin:   "https://kb.example.com/weknora",
			redirect: "https://kb.example.com/weknora" + oauthCallbackPath, ok: true,
		},
		{
			origin:   "http://localhost:5173",
			redirect: "http://localhost:5173" + oauthCallbackPath, ok: true,
		},
		{
			origin:   "http://127.0.0.1:5173",
			redirect: "http://127.0.0.1:5173" + oauthCallbackPath, ok: true,
		},
		{origin: "http://kb.example.com", ok: false},
		{origin: "https://kb.example.com/weknora/../other", ok: false},
		{origin: "https://kb.example.com?a=1", ok: false},
		{origin: "", ok: false},
		{origin: "ftp://kb.example.com", ok: false},
	}
	for _, c := range cases {
		got, err := resolveRedirect(c.origin)
		if c.ok {
			if err != nil || got != c.redirect {
				t.Fatalf("resolveRedirect(%q) = %q, %v; want %q", c.origin, got, err, c.redirect)
			}
			auth, err := BeginAuthorization(7, "admin", "kb", "", site, c.origin, "")
			if err != nil || !strings.Contains(auth.URL, "redirect_uri=") {
				t.Fatalf("BeginAuthorization(%q) failed: %v", c.origin, err)
			}
			u, parseErr := url.Parse(auth.URL)
			if parseErr != nil || u.Query().Get("redirect_uri") != c.redirect {
				t.Fatalf("authorize URL carries redirect_uri=%q, want %q", u.Query().Get("redirect_uri"), c.redirect)
			}
		} else if _, err := resolveRedirect(c.origin); !errors.Is(err, datasource.ErrInvalidConfig) {
			t.Fatalf("resolveRedirect(%q) should reject, got %v", c.origin, err)
		}
	}
}

func TestSharePointDelegatedScopeEnvIsIgnored(t *testing.T) {
	// Scope selection lives in the UI per data source; the old env override is gone.
	t.Setenv("SHAREPOINT_OAUTH_SCOPE", "https://graph.microsoft.com/Files.Read offline_access")
	if got, ok := resolveScope(""); !ok || got != datasource.DefaultSharePointDelegatedScope {
		t.Fatalf("empty mode must fall back to the default scope, got %q", got)
	}
}

func TestSharePointDelegatedScopeModes(t *testing.T) {
	cases := map[string]string{
		"files":          "https://graph.microsoft.com/Files.Read offline_access",
		"files_all":      "https://graph.microsoft.com/Files.Read.All offline_access",
		"sites_all":      "https://graph.microsoft.com/Sites.Read.All offline_access",
		"sites_selected": "https://graph.microsoft.com/Sites.Selected offline_access",
	}
	for mode, want := range cases {
		got, ok := resolveScope(mode)
		if !ok || got != want {
			t.Fatalf("resolveScope(%q) = %q, %v; want %q", mode, got, ok, want)
		}
		if back := datasource.SharePointScopeModeForScope(got); back != mode {
			t.Fatalf("datasource.SharePointScopeModeForScope(%q) = %q; want %q", got, back, mode)
		}
	}
	for _, bad := range []string{"sites.readwrite.all", "mail.readwrite", "offline_access"} {
		if _, ok := resolveScope(bad); ok {
			t.Fatalf("unknown scope mode %q was accepted", bad)
		}
	}

	const tenant = "12345678-1234-1234-1234-123456789abc"
	const site = "https://example.sharepoint.com/sites/demo"
	t.Setenv("SHAREPOINT_OAUTH_TENANT_ID", tenant)
	t.Setenv("SHAREPOINT_OAUTH_CLIENT_ID", tenant)
	t.Setenv("SHAREPOINT_OAUTH_CLIENT_SECRET", "server-app-secret")
	t.Setenv("SHAREPOINT_OAUTH_SCOPE", "")
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))

	auth, err := BeginAuthorization(7, "admin", "kb", "", site, "https://kb.example.com", "files")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(auth.URL)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query().Get("scope"); got != "https://graph.microsoft.com/Files.Read offline_access" {
		t.Fatalf("authorize scope = %q", got)
	}
	if _, err := BeginAuthorization(7, "admin", "kb", "", site,
		"https://kb.example.com", "mail.readwrite"); !errors.Is(err, datasource.ErrInvalidConfig) {
		t.Fatalf("unknown scope mode must be rejected, got %v", err)
	}
	// No mode means the deployment default (Sites.Read.All unless overridden).
	auth, err = BeginAuthorization(7, "admin", "kb", "", site, "https://kb.example.com", "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ = url.Parse(auth.URL)
	if got := u.Query().Get("scope"); got != datasource.DefaultSharePointDelegatedScope {
		t.Fatalf("default scope = %q", got)
	}
}

func TestSharePointRejectsMalformedFrontendBase(t *testing.T) {
	for _, raw := range []string{"example.com", "https://", "://", "https://example.com?x=1"} {
		t.Setenv("FRONTEND_BASE_URL", raw)
		if _, err := resolveRedirect("https://example.com"); err == nil {
			t.Fatalf("accepted invalid frontend base %q", raw)
		}
	}
}

func TestSharePointOriginMustMatchFrontendBaseURL(t *testing.T) {
	t.Setenv("FRONTEND_BASE_URL", "https://kb.example.com/weknora")
	if _, err := resolveRedirect("https://kb.example.com/weknora"); err != nil {
		t.Fatalf("matching origin rejected: %v", err)
	}
	if _, err := resolveRedirect("https://other.example.com"); !errors.Is(err, datasource.ErrInvalidConfig) {
		t.Fatalf("mismatched origin accepted: %v", err)
	}
	t.Setenv("FRONTEND_BASE_URL", "")
	if _, err := resolveRedirect("https://anything.example.com"); err != nil {
		t.Fatalf("unset FRONTEND_BASE_URL must not restrict origins: %v", err)
	}
}

func TestSharePointFilesAllRoutesSitesAndOneDrive(t *testing.T) {
	const tenant = "12345678-1234-1234-1234-123456789abc"
	const host = "example.sharepoint.com"
	t.Setenv("SHAREPOINT_OAUTH_TENANT_ID", tenant)
	t.Setenv("SHAREPOINT_OAUTH_CLIENT_ID", tenant)
	t.Setenv("SHAREPOINT_OAUTH_CLIENT_SECRET", "server-app-secret")
	t.Setenv("SYSTEM_AES_KEY", strings.Repeat("a", 32))
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))

	for _, tc := range []struct {
		name, siteURL string
		wantMeDrive   bool
	}{
		{name: "site URL resolves site", siteURL: "https://" + host + "/sites/demo", wantMeDrive: false},
		{name: "personal URL resolves me drive", siteURL: "https://" + host + "/personal/alex", wantMeDrive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sawMeDrive, sawSite := false, false
			co := NewConnector()
			co.transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "login.microsoftonline.com" {
					return testResponse(200, `{"access_token":"delegated","refresh_token":"next"}`), nil
				}
				switch r.URL.Path {
				case "/v1.0/me/drive":
					sawMeDrive = true
					return testResponse(200, `{"id":"personal","webUrl":"https://`+host+`/personal/alex/Documents"}`), nil
				case "/v1.0/sites/" + host + ":/sites/demo":
					sawSite = true
					return testResponse(200, fmt.Sprintf(`{"id":"%s,%s,%s"}`, host, tenant, tenant)), nil
				case "/v1.0/sites/" + host + "," + tenant + "," + tenant + "/drives":
					return testResponse(200, `{"value":[{"id":"d","name":"Documents"}]}`), nil
				default:
					return nil, fmt.Errorf("unexpected Graph path: %s", r.URL.Path)
				}
			})
			cfg := &types.DataSourceConfig{
				Type: types.ConnectorTypeSharePoint,
				Credentials: map[string]any{
					"auth_mode": DelegatedMode, "tenant_id": tenant, "client_id": tenant,
					"site_url": tc.siteURL, "refresh_token": "tok",
					"scope": "https://graph.microsoft.com/Files.Read.All offline_access",
				},
			}
			if err := co.ValidateCredentials(ctx, cfg); err != nil {
				t.Fatalf("ValidateCredentials failed: %v", err)
			}
			if sawMeDrive != tc.wantMeDrive || sawSite == tc.wantMeDrive {
				t.Fatalf("sawMeDrive=%v sawSite=%v, wantMeDrive=%v", sawMeDrive, sawSite, tc.wantMeDrive)
			}
		})
	}
}
