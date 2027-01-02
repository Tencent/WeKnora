package vlm

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

// TestVLMMaxTokensReadsEnv pins the parsing rules of VLM_MAX_TOKENS: a set and
// positive value wins, everything else falls back to the built-in budget.
func TestVLMMaxTokensReadsEnv(t *testing.T) {
	cases := []struct {
		name string
		env  string
		want int
	}{
		{name: "unset", env: "", want: defaultMaxToks},
		{name: "blank", env: "   ", want: defaultMaxToks},
		{name: "positive", env: "12000", want: 12000},
		{name: "padded positive", env: " 8000 ", want: 8000},
		{name: "zero", env: "0", want: defaultMaxToks},
		{name: "negative", env: "-1", want: defaultMaxToks},
		{name: "not a number", env: "lots", want: defaultMaxToks},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("VLM_MAX_TOKENS", tc.env)
			if got := MaxTokens(); got != tc.want {
				t.Errorf("MaxTokens() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestRemoteAPIVLMSendsConfiguredMaxTokens is the regression test for the
// hard-coded 5000-token budget: a raised VLM_MAX_TOKENS must reach the request
// body instead of being ignored.
func TestRemoteAPIVLMSendsConfiguredMaxTokens(t *testing.T) {
	withVLMSSRFWhitelist(t, "127.0.0.1")
	t.Setenv("VLM_MAX_TOKENS", "12000")

	var lastRequest map[string]interface{}
	server := newVLMChatTestServer(t, &lastRequest)
	defer server.Close()

	v, err := NewRemoteAPIVLM(&Config{
		BaseURL:   server.URL,
		ModelName: "qwen2.5-vl-7b-instruct",
		APIKey:    "sk-test",
	})
	if err != nil {
		t.Fatalf("NewRemoteAPIVLM: %v", err)
	}
	if _, err := v.Predict(t.Context(), [][]byte{testPNG}, "extract the text"); err != nil {
		t.Fatalf("Predict: %v", err)
	}

	got, ok := lastRequest["max_tokens"]
	if !ok {
		t.Fatal("request is missing max_tokens")
	}
	if got != float64(12000) {
		t.Errorf("max_tokens = %v, want 12000", got)
	}
}

// The reservation used by model governance and the request on the wire
// must resolve the same budget from a saved model.
func TestRemoteAPIVLMModelBudget(t *testing.T) {
	withVLMSSRFWhitelist(t, "127.0.0.1")
	for _, tc := range []struct {
		name, extra, env string
		row, spec, want  int
	}{
		{name: "dense page default", want: 16384},
		{name: "row caps default", row: 4096, want: 4096},
		{name: "higher row limit", row: 32768, want: 16384},
		{name: "spec overrides row", row: 16384, spec: 8192, want: 8192},
		{name: "invalid spec uses row", row: 8192, spec: -1, want: 8192},
		{name: "process override", env: "12000", row: 8192, want: 12000},
		{name: "model overrides process", extra: " 24000 ", env: "12000", want: 24000},
		{name: "invalid model setting", extra: "lots", env: "7000", want: 7000},
		{name: "nonpositive settings", extra: "-1", env: "0", row: 2048, want: 2048},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("VLM_MAX_TOKENS", tc.env)
			var request map[string]any
			server := newVLMChatTestServer(t, &request)
			defer server.Close()

			model := &types.Model{
				Name:   "generic-vision",
				Source: types.ModelSourceRemote,
				Parameters: types.ModelParameters{
					BaseURL:         server.URL,
					Provider:        "generic",
					MaxOutputTokens: tc.row,
					ExtraConfig:     map[string]string{"max_tokens": tc.extra},
				},
			}
			if tc.spec != 0 {
				model.Parameters.Spec = &types.ModelSpecOverride{MaxOutputTokens: tc.spec}
			}
			v, err := NewRemoteAPIVLM(ConfigFromModel(model, "", ""))
			if err != nil {
				t.Fatal(err)
			}
			if got := OutputLimit(v, nil); got != tc.want {
				t.Errorf("OutputLimit = %d, want %d", got, tc.want)
			}
			if _, err := v.Predict(t.Context(), [][]byte{testPNG}, "extract text"); err != nil {
				t.Fatal(err)
			}
			if got := request["max_tokens"]; got != float64(tc.want) {
				t.Errorf("max_tokens = %v, want %d", got, tc.want)
			}
		})
	}
}

// TestRemoteAPIVLMTruncationReportsConfiguredMaxTokens checks that the
// truncation error quotes the budget that was actually requested, so an
// operator reading the log knows which cap to raise.
func TestRemoteAPIVLMTruncationReportsConfiguredMaxTokens(t *testing.T) {
	withVLMSSRFWhitelist(t, "127.0.0.1")
	t.Setenv("VLM_MAX_TOKENS", "7000")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"index": 0, "message": map[string]any{"role": "assistant", "content": ""},
				"finish_reason": "length",
			}},
		})
	}))
	defer server.Close()

	v, err := NewRemoteAPIVLM(&Config{BaseURL: server.URL, ModelName: "generic-vision", Provider: "generic"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := v.Predict(t.Context(), [][]byte{testPNG}, "extract text")
	if got != "" {
		t.Fatalf("content = %q, want empty", got)
	}
	if !errors.Is(err, ErrTruncatedCompletion) {
		t.Fatalf("error = %v, want ErrTruncatedCompletion", err)
	}
	if want := fmt.Sprintf("at %s tokens", strconv.Itoa(7000)); !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to mention the configured budget (%s)", err, want)
	}
}
