package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestUpdateAPIPrincipalSecretIntent(t *testing.T) {
	for _, tc := range []struct {
		name    string
		secret  string
		clear   bool
		present bool
		wantErr bool
	}{
		{name: "preserve"},
		{name: "replace", secret: "replacement", present: true},
		{name: "clear", clear: true, present: true},
		{name: "conflict", clear: true, secret: "replacement", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			transport := tagTransport(func(req *http.Request) (*http.Response, error) {
				called = true
				if req.Method != http.MethodPut || req.URL.Path != "/api/v1/tenants/1/api-principal-config" {
					t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
				}
				var body map[string]interface{}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				secret, present := body["hmac_secret"]
				if present != tc.present || (present && secret != tc.secret) {
					t.Errorf("hmac_secret = %v, present=%v; want %q, present=%v",
						secret, present, tc.secret, tc.present)
				}
				if body["mode"] != "tenant" || body["require_direct_header"] != true {
					t.Errorf("other config fields lost: %v", body)
				}
				if _, ok := body["ClearHMACSecret"]; ok {
					t.Error("client-only option leaked onto wire")
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"success":true,"data":{"mode":"tenant"}}`)),
				}, nil
			})
			c := NewClient("https://example.test", WithTransport(transport))
			_, err := c.UpdateAPIPrincipalConfig(context.Background(), 1, &UpdateAPIPrincipalConfigRequest{
				Mode: APIPrincipalModeTenant, RequireDirectHeader: true,
				HMACSecret: tc.secret, ClearHMACSecret: tc.clear,
			})
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr=%v", err, tc.wantErr)
			}
			if called == tc.wantErr {
				t.Errorf("HTTP called=%v, want %v", called, !tc.wantErr)
			}
		})
	}
}
