package vlm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

// Keep this file on pre-existing API names so the exact same contract runs on
// the accepted baseline; the baseline must fail behavior, not compilation.
func TestOCRExtractionTruncationContract(t *testing.T) {
	withVLMSSRFWhitelist(t, "127.0.0.1")
	for _, tc := range []struct {
		name, content  string
		ocr, wantError bool
	}{
		{"partial_text", "Part number 0007, 12.50%", true, true},
		{"partial_table", "| Item | Value |\n| --- | --- |\n| IRQ_01 | 17", true, true},
		{"empty_response", "", true, true},
		{"legacy_caption", "Existing partial description", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				require.NoError(t, json.NewEncoder(w).Encode(map[string]any{
					"choices": []any{map[string]any{
						"index": 0, "message": map[string]any{"role": "assistant", "content": tc.content},
						"finish_reason": "length",
					}},
				}))
			}))
			defer server.Close()
			model, err := NewRemoteAPIVLM(&Config{
				BaseURL: server.URL, ModelName: "generic-vision", Provider: "generic",
			})
			require.NoError(t, err)
			ctx := context.Background()
			if tc.ocr {
				ctx = WithOCRExtraction(ctx)
			}
			got, err := model.Predict(ctx, [][]byte{testPNG}, "extract visible text")
			require.EqualValues(t, 1, calls.Load(), "unscoped truncation must never invoke the model a second time")
			if tc.wantError {
				require.Empty(t, got, "partial OCR must not become published text")
				require.Error(t, err)
				require.True(t, strings.Contains(err.Error(), "truncated"))
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.content, got)
			}
		})
	}
}
