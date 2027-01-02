package dashscopedecision

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClassifySendsChatMessageAsDecisionState(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/compatible-mode/v1/systemone", r.URL.Path)
		assert.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
		var body json.RawMessage
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&body)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		assert.JSONEq(t, `{
			"model":"decision-model",
			"state":"退款还没到账",
			"questions":{"intent":{"type":"choice","instructions":"Choose the support intent","criteria":{"billing":"Billing or refunds","technical":"Technical issues"}}}
		}`, string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"answers":{"intent":{"type":"choice","choice":"billing","confidence":0.92}}}`))
	}))
	defer server.Close()

	client := New(api.Endpoint{BaseURL: server.URL, Model: "decision-model", Auth: api.BearerAuth("test-key"), Client: server.Client()})
	result, err := client.Classify(t.Context(), "退款还没到账", "Choose the support intent", map[string]string{"billing": "Billing or refunds", "technical": "Technical issues"})
	require.NoError(t, err)
	require.Equal(t, Classification{Intent: "billing", Confidence: 0.92}, result)
}

func TestClassifyRejectsUnusableProviderResponses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		error  string
	}{
		{"provider unavailable", http.StatusServiceUnavailable, `{"code":"Unavailable"}`, "503"},
		{"provider error in successful response", http.StatusOK, `{"code":"InvalidParameter"}`, "InvalidParameter"},
		{"missing answer", http.StatusOK, `{"answers":{}}`, "missing the intent"},
		{"unknown intent", http.StatusOK, `{"answers":{"intent":{"type":"choice","choice":"sales","confidence":0.92}}}`, "unknown intent"},
		{"missing confidence", http.StatusOK, `{"answers":{"intent":{"type":"choice","choice":"billing"}}}`, "invalid intent confidence"},
		{"malformed JSON", http.StatusOK, `{"answers":`, "decode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SSRF_WHITELIST", "127.0.0.1")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			client := New(api.Endpoint{BaseURL: server.URL, Model: "decision-model", Client: server.Client()})
			result, err := client.Classify(t.Context(), "refund status", "Choose the support intent", map[string]string{"billing": "Billing", "technical": "Technical"})
			require.ErrorContains(t, err, tc.error)
			require.Zero(t, result)
		})
	}
}

func TestClassifyHonorsDeadline(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Flush headers to make the deadline expire while reading the decision.
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	client := New(api.Endpoint{BaseURL: server.URL, Model: "decision-model", Client: server.Client()})
	result, err := client.Classify(ctx, "refund status", "Choose the support intent", map[string]string{"billing": "Billing", "technical": "Technical"})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Zero(t, result)
}
