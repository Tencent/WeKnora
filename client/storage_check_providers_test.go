package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckStorageEngineProviderConfig(t *testing.T) {
	for _, provider := range []string{"oss", "ks3", "s3"} {
		t.Run(provider, func(t *testing.T) {
			var request StorageCheckRequest
			input := `{"provider":"` + provider + `","` + provider + `":{"bucket_name":"example-bucket"}}`
			if err := json.Unmarshal([]byte(input), &request); err != nil {
				t.Fatal(err)
			}
			transport := tagTransport(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodPost || req.URL.Path != "/api/v1/system/storage-engine-check" {
					t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
				}
				var received map[string]json.RawMessage
				if err := json.NewDecoder(req.Body).Decode(&received); err != nil {
					t.Fatal(err)
				}
				var config map[string]string
				if err := json.Unmarshal(received[provider], &config); err != nil {
					t.Errorf("provider config lost: %v", err)
				}
				if config["bucket_name"] != "example-bucket" {
					t.Errorf("config = %v, want the supplied bucket", config)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"data":{"ok":true,"message":"connected"}}`)),
					Header:     make(http.Header),
				}, nil
			})
			result, err := NewClient("https://example.test", WithTransport(transport)).CheckStorageEngine(
				context.Background(), &request,
			)
			if err != nil || result == nil || !result.OK {
				t.Fatalf("result = %#v, err = %v", result, err)
			}
		})
	}
}

func TestReconnectDocReaderResult(t *testing.T) {
	for _, tc := range []struct {
		name, body, wantError string
		status                int
	}{
		{"failed reconnect", `{"code":1,"msg":"连接失败: probe refused"}`, "连接失败: probe refused", http.StatusOK},
		{"empty failure reason", `{"code":1,"msg":""}`, "code 1", http.StatusOK},
		{"blank failure reason", `{"code":1,"msg":"   "}`, "code 1", http.StatusOK},
		{"connected", `{"code":0,"msg":"连接成功","connected":true}`, "", http.StatusOK},
		{"message is not the outcome", `{"code":0,"msg":"diagnostic text"}`, "", http.StatusOK},
		{"malformed result", `{"code":`, "", http.StatusOK},
		{"noninteger result code", `{"code":"1","msg":"failed"}`, "", http.StatusOK},
		{"forbidden", `{"error":{"code":1002,"message":"SystemAdmin required"}}`, "", http.StatusForbidden},
		{"unavailable", `{"code":1,"msg":"document converter not initialized"}`, "", http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/system/docreader/reconnect" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				if got := r.Header.Get("Authorization"); got != "Bearer fixture-jwt" {
					t.Errorf("Authorization = %q, want the supplied JWT", got)
				}
				var request map[string]string
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				if len(request) != 1 || request["addr"] != "https://docreader.example.test" {
					t.Errorf("request body changed: %v", request)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			err := NewClient(server.URL, WithBearerToken("fixture-jwt")).ReconnectDocReader(
				context.Background(), "https://docreader.example.test",
			)
			if tc.status != http.StatusOK {
				var apiErr *APIError
				if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.status || apiErr.Body != tc.body {
					t.Fatalf("error = %v, want unchanged HTTP API error", err)
				}
				return
			}
			if tc.name == "malformed result" || tc.name == "noninteger result code" {
				if err == nil {
					t.Fatal("invalid result was reported as success")
				}
			} else if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Errorf("error = %v, want the server's failure reason or code", err)
				}
			} else if err != nil {
				t.Errorf("successful reconnect failed: %v", err)
			}
		})
	}
}

func TestReconnectDocReaderPreservesContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := NewClient("http://127.0.0.1:1").ReconnectDocReader(ctx, "https://docreader.example.test")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context cancellation", err)
	}
}
