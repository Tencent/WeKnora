package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/personalplan"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestModelOAuthBrowserBoundary(t *testing.T) {
	const origin = "http://127.0.0.1:18082"
	post := func(from, contentType, source string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/model-oauth/providers/chatgpt",
			strings.NewReader(`{"action":"connect"}`))
		req.Header.Set("Origin", from)
		req.Header.Set("Content-Type", contentType)
		c.Request = req.WithContext(types.WithPrincipalAuthSource(req.Context(), source))
		manageModelOAuth(c, personalplan.Default, personalplan.ChatGPTID)
		return w
	}
	t.Setenv(personalplan.OriginEnv, "")
	off := post(origin, "application/json", types.AuthSourceWeb)
	if off.Code != 200 || !strings.Contains(off.Body.String(), `"available":false`) {
		t.Fatal("not disabled by default")
	}
	t.Setenv(personalplan.OriginEnv, origin)
	for _, attempt := range []*httptest.ResponseRecorder{
		post("http://localhost:18081", "application/json", types.AuthSourceWeb),
		post("null", "application/json", types.AuthSourceWeb),
		post(origin, "text/plain", types.AuthSourceWeb),
		post(origin, "application/json", types.AuthSourceAPITenantKey),
		post(origin, "application/json", types.AuthSourceEmbed),
		post(origin, "application/json", types.AuthSourceWeb), // No user or tenant.
	} {
		if attempt.Code != http.StatusForbidden || attempt.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("accepted an untrusted browser, content type or principal")
		}
	}
}

type oauthFixture struct {
	id, redirect string
	received     personalplan.Command
}

func (f *oauthFixture) Descriptor() personalplan.Descriptor {
	return personalplan.Descriptor{
		ID: f.id, Label: f.id, Name: f.id,
		AuthorizationOrigin: "https://" + f.id + ".invalid",
	}
}
func (f *oauthFixture) Open(types.Caller) (personalplan.Connection, error) { return f, nil }
func (f *oauthFixture) State() personalplan.State                          { return personalplan.State{} }

func (f *oauthFixture) Manage(_ context.Context, cmd personalplan.Command) personalplan.State {
	f.received = cmd
	if cmd.Action == "connect" {
		return personalplan.State{Redirect: f.redirect}
	}
	return personalplan.State{Result: "ok"}
}
func (f *oauthFixture) Chat(string) chat.Chat { panic("unexpected inference") }

func TestModelOAuthProviderBinding(t *testing.T) {
	const origin = "http://127.0.0.1:18082"
	t.Setenv(personalplan.OriginEnv, origin)
	first := &oauthFixture{id: "first", redirect: "https://first.invalid/oauth"}
	other := &oauthFixture{id: "other", redirect: "https://unregistered.invalid/oauth"}
	registry := personalplan.NewRegistry(first, other)
	post := func(id, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		r := httptest.NewRequest(http.MethodPost, "/api/v1/model-oauth/providers/"+id, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		ctx := types.WithPrincipalAuthSource(r.Context(), types.AuthSourceWeb)
		ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(5))
		ctx = context.WithValue(ctx, types.UserIDContextKey, "a")
		c.Request = r.WithContext(ctx)
		manageModelOAuth(c, registry, id)
		return w
	}
	const start = `{"action":"connect"}`
	const finish = `{"action":"finish","callback":"code=example&state=test"}`
	if post("missing", start, nil).Code != 404 || post("other", start, nil).Code != 502 {
		t.Fatal("unregistered provider or authorization origin accepted")
	}
	w := post("first", start, nil)
	if w.Code != 200 || len(w.Result().Cookies()) != 1 {
		t.Fatal("no browser binding")
	}
	cookie := w.Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.Path != "/api/v1/model-oauth/providers/first" ||
		cookie.Value != first.received.Browser {
		t.Fatal("cookie scope")
	}
	if got := post("other", finish, cookie); !strings.Contains(got.Body.String(), `"result":"invalid"`) {
		t.Fatal("another provider's cookie accepted")
	}
	if post("first", finish, cookie).Code != 200 || first.received.Callback.Get("state") != "test" ||
		first.received.Browser != cookie.Value {
		t.Fatal("callback not routed to original provider")
	}
	if post("first", `{"action":"legacy-enable"}`, cookie).Code != 400 {
		t.Fatal("legacy action exposed by generic API")
	}
}
