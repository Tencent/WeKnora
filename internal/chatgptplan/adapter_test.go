package chatgptplan

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fixture(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func newTestAdapter(t *testing.T) *adapter {
	t.Helper()
	store, err := NewStore(t.TempDir(), testOrigin, "", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	acc, err := store.Account(7, "member")
	if err != nil {
		t.Fatal(err)
	}
	return acc.a
}

const completed = `data: {"type":"response.output_text.delta","delta":"OK"}

data: {"type":"response.completed","response":{"status":"completed",
data: "output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"OK"}]}]}}

`

func TestSignInToQuickQA(t *testing.T) {
	a := newTestAdapter(t)
	browser := randomID()
	location, err := url.Parse(a.begin(browser, ""))
	if err != nil {
		t.Fatal(err)
	}
	query := location.Query()
	challenge := sha256.Sum256([]byte(a.pending.Verifier))
	if query.Get("client_id") != dynamicID || query.Get("redirect_uri") != a.redirect ||
		query.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(challenge[:]) ||
		!strings.Contains(query.Get("scope"), planScope) || query.Get("ext_agent_host_id") != a.Host {
		t.Fatal("invalid initial authorization")
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	id := jwt.NewWithClaims(jwt.SigningMethodRS256, claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: issuer, Subject: "account1", Audience: jwt.ClaimStrings{"issued"},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
		}, Nonce: query.Get("nonce"), Email: "sample@example.invalid",
	})
	id.Header["kid"] = "test"
	signed, err := id.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	verifier := a.pending.Verifier
	var calls atomic.Int32
	a.http = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case issuer + "/api/accounts/oauth/token":
			if r.FormValue("client_id") != "issued" || r.FormValue("code_verifier") != verifier ||
				r.FormValue("redirect_uri") != a.redirect || r.FormValue("resource") != resource {
				t.Error("invalid exchange")
			}
			grantBody, err := json.Marshal(map[string]any{
				"access_token": "secret-access", "refresh_token": "secret-refresh",
				"expires_in": 3600, "scope": "openid " + planScope, "id_token": signed, "token_type": "Bearer",
			})
			if err != nil {
				return nil, err
			}
			return fixture(200, string(grantBody)), nil
		case issuer + "/.well-known/jwks.json":
			n := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
			return fixture(200, fmt.Sprintf(`{"keys":[{"kid":"test","kty":"RSA","e":"AQAB","n":%q}]}`, n)), nil
		case resource + "/models":
			if r.Header.Get("Authorization") != "Bearer secret-access" {
				t.Error("missing token")
			}
			return fixture(200, `{"models":[{"slug":"hidden"},{"slug":"active","visibility":"list"}]}`), nil
		case resource + "/responses":
			calls.Add(1)
			var upstream map[string]any
			if err := json.NewDecoder(r.Body).Decode(&upstream); err != nil {
				return nil, err
			}
			if upstream["model"] != "active" || upstream["stream"] != true || upstream["store"] != false ||
				upstream["temperature"] != nil || upstream["max_output_tokens"] != nil ||
				r.Header.Get("Authorization") != "Bearer secret-access" {
				t.Error("wrong protocol or credentials")
			}
			return fixture(200, completed), nil
		case issuer + "/api/accounts/oauth/revoke":
			if r.FormValue("token") != "secret-refresh" {
				t.Error("wrong revocation token")
			}
			return fixture(200, ""), nil
		default:
			t.Error("unexpected destination")
			return fixture(404, ""), nil
		}
	})}
	ctx := t.Context()
	v := url.Values{"state": {query.Get("state")}, "code": {"returned-code"}, "client_id": {"issued"}}
	if a.finish(ctx, "wrong browser", v) != "invalid" {
		t.Fatal("accepted unrelated session")
	}
	if got := a.finish(ctx, browser, v); got != "connected" {
		t.Fatal(got)
	}
	if a.finish(ctx, browser, v) != "invalid" {
		t.Fatal("replayed code")
	}
	if _, err := a.verify(ctx, signed, "issued", "fresh-nonce"); err == nil {
		t.Fatal("accepted mismatched nonce")
	}
	if _, err := a.verify(ctx, signed, "other-client", query.Get("nonce")); err == nil {
		t.Fatal("accepted wrong audience")
	}
	if got := a.catalog(ctx); got != "" || len(a.models) != 1 {
		t.Fatal("unexpected catalog", got)
	}
	if _, _, got := a.ready(ctx, ""); got != "disabled" {
		t.Fatal("enabled without user test")
	}
	if got := a.testModel(ctx, "hidden"); got != "catalog" {
		t.Fatal(got)
	}
	if got := a.testModel(ctx, "active"); got != "tested" {
		t.Fatal(got)
	}
	if got := a.enableModel("active"); got != "enabled" {
		t.Fatal(got)
	}
	if calls.Load() != 1 {
		t.Fatal("saving must not repeat inference")
	}
	info, err := os.Stat(a.path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("credential file permissions")
	}
	restored := &adapter{path: a.path, http: a.http, box: a.box, owner: a.owner, redirect: a.redirect}
	if err := restored.load(); err != nil || restored.Host != a.Host || restored.find("issued").Model != "active" {
		t.Fatal("failed to restore registration")
	}
	if got := restored.logout(ctx, "issued"); got != "signedout" {
		t.Fatal(got)
	}
	if err := a.load(); err != nil || a.find("issued").Access != "" || a.Active != "" {
		t.Fatal("logout was not durable")
	}
	next, err := url.Parse(a.begin(browser, "issued"))
	if err != nil || next.Query().Get("client_id") != "issued" || next.Query().Has("agent_name_hint") {
		t.Fatal("lost client ID")
	}
}

func TestRefreshSerialized(t *testing.T) {
	a := newTestAdapter(t)
	a.Active = "app1"
	a.Profiles = []profile{{Client: "app1", Refresh: "old", Access: "expired", Scope: planScope, Model: "model"}}
	var calls atomic.Int32
	a.http = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.FormValue("refresh_token") != "old" || r.FormValue("client_id") != "app1" || r.Form.Has("scope") {
			t.Error("refresh request")
		}
		return fixture(200,
			`{"token_type":"Bearer","access_token":"new","refresh_token":"next","expires_in":3600}`), nil
	})}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			token, _, err := a.ready(t.Context(), "")
			if err != "" || token != "new" {
				t.Error("failed to renew")
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 || a.find("app1").Refresh != "next" {
		t.Fatal("duplicate refresh or lost rotation")
	}
	a.find("app1").Scope = "openid"
	if _, _, problem := a.ready(t.Context(), ""); problem != "scope" {
		t.Fatal("identity-only token allowed")
	}
}

func TestFailures(t *testing.T) {
	for _, tc := range []struct{ data, want string }{
		{
			`{"type":"response.failed","response":{"error":{"code":"subscription_sharing_usage_limit_exceeded"}}}`,
			"limit",
		},
		{`{"type":"response.incomplete"}`, "upstream"},
		{`{"type":"response.output_text.delta","delta":"partial"}`, "stream"},
	} {
		_, got := relay(strings.NewReader("data: "+tc.data+"\n\n"), nil)
		if got != tc.want {
			t.Errorf("got %s, want %s", got, tc.want)
		}
	}
	a := newTestAdapter(t)
	a.begin("browser", "")
	reply := url.Values{"state": {a.pending.State}, "error": {"access_denied"}}
	if a.finish(t.Context(), "browser", reply) != "denied" || a.pending != nil {
		t.Error("denial not handled")
	}
}
