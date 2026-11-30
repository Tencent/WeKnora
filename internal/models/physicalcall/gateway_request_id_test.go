package physicalcall

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGatewayRequestIDHeadersSurviveInterruptedBody(t *testing.T) {
	for _, header := range []string{"X-Oneapi-Request-Id", "X-New-Api-Request-Id"} {
		t.Run(header, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set(header, "gateway-header-id")
				w.Header().Set("Content-Length", "100")
				_, _ = io.WriteString(w, `{"choices":[]}`)
			}))
			defer server.Close()
			recorder := &memoryRecorder{}
			ctx, observation := Observe(scopeContext(recorder))
			_, err := send(ctx, t, clientFor(server), server.URL)
			if err == nil || !errors.Is(observation.Err(), ErrOutcomeUnknown) {
				t.Fatalf("interrupted sent request lost unresolved state: %v", err)
			}
			if len(recorder.headers) != 1 || recorder.headers[0].ProviderRequestID != "gateway-header-id" ||
				len(recorder.finished) != 1 || recorder.finished[0].ProviderRequestID != "gateway-header-id" {
				t.Fatal("gateway request ID must survive both headers and incomplete terminal audit")
			}
		})
	}
}

func TestGatewayErrorBodyRequestIDPreservesRetrySafety(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"error":{"type":"new_api_error",`+
					`"message":"synthetic gateway rejection (request id: gateway-error-id)"}}`)
			}))
			defer server.Close()
			recorder := &memoryRecorder{}
			ctx, observation := Observe(scopeContext(recorder))
			if _, err := send(ctx, t, clientFor(server), server.URL); err != nil {
				t.Fatal(err)
			}
			if len(recorder.finished) != 1 || recorder.finished[0].ProviderRequestID != "gateway-error-id" {
				t.Fatal("complete gateway error request ID missing from terminal record")
			}
			safe := status == http.StatusForbidden
			if RetrySafeHTTPError(recorder.finished[0]) != safe || (observation.Err() == nil) != safe {
				t.Fatal("request ID enrichment changed rejection/unknown replay classification")
			}
		})
	}
}

func TestGatewayBodyRequestIDIsBoundedAndNotModelContent(t *testing.T) {
	message := func(kind, text string) []byte {
		body, err := json.Marshal(map[string]any{"error": map[string]string{"type": kind, "message": text}})
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	for _, tc := range []struct {
		name   string
		status int
		body   []byte
		want   string
	}{
		{"gateway suffix", 403, message("new_api_error", "no quota (request id: gw-123:abc)"), "gw-123:abc"},
		{"explicit root", 500, []byte(`{"request_id":"root-id"}`), "root-id"},
		{"explicit error", 500, []byte(`{"error":{"request_id":"error-id"}}`), "error-id"},
		{"other error text", 403, message("other", "no quota (request id: untrusted)"), ""},
		{"success is not an error ID", 200, message("new_api_error", "(request id: generated-text)"), ""},
		{"completion ID", 500, []byte(`{"id":"chatcmpl-not-a-request-id"}`), ""},
		{"no closing suffix", 403, message("new_api_error", "(request id: gw-123) extra"), ""},
		{"oversized", 403, message("new_api_error", "(request id: "+strings.Repeat("a", 257)+")"), ""},
		{"control characters", 403, message("new_api_error", "(request id: gw\nsecret)"), ""},
		{"invalid JSON", 403, []byte(`{"error":`), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := gatewayErrorRequestID(tc.status, tc.body); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGatewayRequestIDHeaderHasPriorityAndRejectsControls(t *testing.T) {
	h := http.Header{"X-Request-Id": []string{"upstream-id"}, "X-Oneapi-Request-Id": []string{"gateway-id"}}
	if got := providerID(h); got != "upstream-id" {
		t.Fatalf("standard request header lost priority: %q", got)
	}
	h.Set("X-Request-Id", "invalid\r\nvalue")
	if got := providerID(h); got != "gateway-id" {
		t.Fatalf("invalid header prevented safe gateway header: %q", got)
	}
}
