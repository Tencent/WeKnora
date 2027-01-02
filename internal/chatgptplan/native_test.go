package chatgptplan

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

const testOrigin = "http://127.0.0.1:18082"

func activeAccount(t *testing.T, store *Store) Account {
	t.Helper()
	acc, err := store.Account(7, "member")
	if err != nil {
		t.Fatal(err)
	}
	acc.a.Active = "issued"
	acc.a.Profiles = []profile{{
		Client: "issued", Subject: "sub-123", Email: "example@example.invalid",
		Access: "private-token", Refresh: "refresh-token", Scope: planScope,
		Model: "sample", Expires: time.Now().Add(time.Hour),
	}}
	if err := acc.a.save(); err != nil {
		t.Fatal(err)
	}
	return acc
}

func TestNativeIsolationAndRestart(t *testing.T) {
	dir, key := t.TempDir(), bytes.Repeat([]byte{42}, 32)
	for _, origin := range []string{
		"https://example.invalid", "http://127.0.0.1:18082/more", "http://127.0.0.1:0",
		"http://localhost:18082",
	} {
		if _, err := NewStore(dir, origin, "", key); err == nil {
			t.Fatal("accepted invalid origin")
		}
	}
	if _, err := NewStore(dir, testOrigin, "", nil); err == nil {
		t.Fatal("missing key accepted")
	}
	store, err := NewStore(dir, testOrigin, "", key)
	if err != nil {
		t.Fatal(err)
	}
	acc := activeAccount(t, store)
	id := acc.State().ModelID
	if id == "" {
		t.Fatal("missing model")
	}
	data, err := os.ReadFile(acc.a.path)
	if err != nil {
		t.Fatal(err)
	}
	public, _ := json.Marshal(acc.State())
	for _, secret := range []string{"private-token", "refresh-token", "issued", "sub-123"} {
		if bytes.Contains(public, []byte(secret)) || bytes.Contains(data, []byte(secret)) {
			t.Fatal("secret leaked")
		}
	}
	info, err := os.Stat(acc.a.path)
	if err != nil || info.Mode().Perm() != 0o600 || json.Valid(data) {
		t.Fatal("unprotected credentials")
	}
	again, _ := NewStore(dir, testOrigin, "", key)
	loaded, err := again.Account(7, "member")
	if err != nil || loaded.State().ModelID != id {
		t.Fatal("restart lost model selection")
	}
	other, err := again.Account(7, "other")
	if err != nil || other.State().Connected {
		t.Fatal("cross-user registration")
	}
	tenant, err := again.Account(8, "member")
	if err != nil || tenant.State().Connected {
		t.Fatal("cross-tenant registration")
	}
	wrong, _ := NewStore(dir, testOrigin, "", bytes.Repeat([]byte{19}, 32))
	if _, err := wrong.Account(7, "member"); err == nil {
		t.Fatal("wrong key accepted")
	}
	if err := os.WriteFile(other.a.path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	swapped, _ := NewStore(dir, testOrigin, "", key)
	if _, err := swapped.Account(7, "other"); err == nil {
		t.Fatal("swapped encrypted file accepted")
	}
}

func TestNativeRegistrationAndStream(t *testing.T) {
	store, err := NewStore(t.TempDir(), testOrigin, "", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	acc := activeAccount(t, store)
	ctx := t.Context()
	start := acc.Manage(ctx, url.Values{"action": {"connect"}}, "browser")
	dest, err := url.Parse(start.Redirect)
	if err != nil || dest.Query().Get("redirect_uri") != testOrigin+"/auth/callback" ||
		dest.Query().Get("client_id") != "issued" {
		t.Fatal("wrong callback or registration")
	}
	denied := url.Values{"action": {"finish"}, "state": {dest.Query().Get("state")}, "error": {"access_denied"}}
	for _, test := range []struct{ browser, result string }{
		{"other", "invalid"}, {"browser", "denied"}, {"browser", "invalid"},
	} {
		if got := acc.Manage(ctx, denied, test.browser); got.Result != test.result || got.ModelID == "" {
			t.Fatal("browser binding, replay or cancellation")
		}
	}
	calls := 0
	acc.a.http = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != resource+"/responses" || r.Header.Get("Authorization") != "Bearer private-token" {
			t.Error("wrong destination or auth")
		}
		var q question
		if json.NewDecoder(r.Body).Decode(&q) != nil || q.Model != "sample" || !q.Stream || q.Store ||
			q.Input[0]["role"] != "developer" {
			t.Error("invalid upstream body")
		}
		return fixture(200, completed), nil
	})}
	client := acc.Client(acc.State().ModelID)
	ask := func(target, opts string) (string, error) {
		body := `{"model":"ChatGPT-Plan","input":[{"role":"system","content":"hi"}],"store":true` + opts + `}`
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer func() { _ = res.Body.Close() }()
		output, err := io.ReadAll(res.Body)
		return string(output), err
	}
	destURL := resource + "/responses"
	if got, err := ask(destURL, ""); err != nil || !json.Valid([]byte(got)) || !strings.Contains(got, "OK") {
		t.Fatal("blocking request", err)
	}
	if got, err := ask(destURL, `,"stream":true`); err != nil || !strings.Contains(got, "response.completed") {
		t.Fatal("streaming request", err)
	}
	if _, err := ask("https://example.invalid", ""); err == nil {
		t.Fatal("alternate target")
	}
	for _, extra := range []string{
		`,"tools":[{}]`,
		`,"tools":[{"type":"tool_search"}]`,
		`,"tools":[{"type":"mcp","server_url":"https://example.invalid"}]`,
	} {
		if _, err := ask(destURL, extra); err == nil {
			t.Fatal("unsupported or malformed tool accepted")
		}
	}
	acc.a.Profiles[0].Model = "changed"
	if _, err := ask(destURL, ""); err == nil {
		t.Fatal("stale selection")
	}
	if state := acc.Manage(ctx, url.Values{"action": {"pause"}}, "browser"); !state.Connected || state.ModelID != "" {
		t.Fatal("pause")
	}
	if _, err := ask(destURL, ""); err == nil || calls != 2 {
		t.Fatal("paused request reached upstream")
	}
}
