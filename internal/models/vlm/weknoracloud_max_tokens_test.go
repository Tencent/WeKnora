package vlm

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// WeKnoraCloud has its own fixed budget, including for admission checks.
func TestWeKnoraCloudVLMSendsHistoricalBudget(t *testing.T) {
	t.Setenv("VLM_MAX_TOKENS", "32000")

	var lastBody weKnoraCloudVLMRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&lastBody); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()

	vlm := newTestWeKnoraCloudVLM(server.URL, server.Client())
	if _, err := vlm.Predict(t.Context(), nil, "describe this page"); err != nil {
		t.Fatalf("Predict() error = %v", err)
	}
	if lastBody.MaxTokens != 5000 {
		t.Errorf("max_tokens = %d, want 5000", lastBody.MaxTokens)
	}
	if got := OutputLimit(vlm, nil); got != lastBody.MaxTokens {
		t.Errorf("OutputLimit = %d, sent %d", got, lastBody.MaxTokens)
	}
}
