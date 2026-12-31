package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSessionSecretMethodsWire(t *testing.T) {
	expiresAt := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	var seen []string
	transport := tagTransport(func(req *http.Request) (*http.Response, error) {
		seen = append(seen, req.Method+" "+req.URL.Path)
		wire := `{"success":true}`
		switch req.Method {
		case http.MethodPut:
			var body map[string]string
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["secret"] != "tok" || body["expires_at"] != "2030-01-02T03:04:05Z" {
				t.Errorf("unexpected body %v", body)
			}
			wire = `{"success":true,"data":{"configured":true,"updated_at":"2029-12-31T00:00:00Z"}}`
		case http.MethodGet:
			wire = `{"success":true,"data":{"scope_token":{"configured":true,"updated_at":"2029-12-31T00:00:00Z"}}}`
		}
		return &http.Response{
			StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(wire)), Header: make(http.Header),
		}, nil
	})
	c := NewClient("https://example.test", WithTransport(transport))
	ctx := context.Background()

	status, err := c.SetSessionSecret(ctx, "s1", "scope_token", "tok", &expiresAt)
	if err != nil || !status.Configured {
		t.Fatalf("SetSessionSecret = %+v, %v", status, err)
	}
	listed, err := c.ListSessionSecrets(ctx, "s1")
	if err != nil || !listed["scope_token"].Configured {
		t.Fatalf("ListSessionSecrets = %+v, %v", listed, err)
	}
	if err := c.DeleteSessionSecret(ctx, "s1", "scope_token"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"PUT /api/v1/sessions/s1/secrets/scope_token",
		"GET /api/v1/sessions/s1/secrets",
		"DELETE /api/v1/sessions/s1/secrets/scope_token",
	}
	if strings.Join(seen, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests = %v, want %v", seen, want)
	}
}

func TestMCPAuthConfigCarriesDynamicHeaders(t *testing.T) {
	raw := `{"dynamic_headers":[{"header":"X-Scope-Token","source":"session_secret",` +
		`"name":"scope_token","required":true}]}`
	var auth MCPAuthConfig
	if err := json.Unmarshal([]byte(raw), &auth); err != nil {
		t.Fatal(err)
	}
	want := MCPDynamicHeader{Header: "X-Scope-Token", Source: "session_secret", Name: "scope_token", Required: true}
	if len(auth.DynamicHeaders) != 1 || auth.DynamicHeaders[0] != want {
		t.Fatalf("DynamicHeaders = %+v", auth.DynamicHeaders)
	}
	out, err := json.Marshal(MCPAuthConfig{AuthType: "bearer"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "dynamic_headers") {
		t.Errorf("an unset list must be left out so an update keeps the stored mapping: %s", out)
	}
}
