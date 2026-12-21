package docparser

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// TestPaddleOCRVLRecognitionSettings verifies the self-hosted request body while
// covering both the legacy defaults and the configurable recognition settings.
func TestPaddleOCRVLRecognitionSettings(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1,localhost")
	t.Cleanup(func() { utils.SetSSRFWhitelistFromRaw("") })

	defaultLabels := []interface{}{
		"header", "header_image", "footer", "footer_image",
		"number", "footnote", "aside_text",
	}

	for _, tt := range []struct {
		name      string
		overrides map[string]string
		wantOCR   bool
		wantLabel []interface{}
		wantPen   float64
	}{
		{
			name:      "defaults",
			wantOCR:   false,
			wantLabel: defaultLabels,
			wantPen:   1,
		},
		{
			name: "configured",
			overrides: map[string]string{
				"paddleocr_vl_use_ocr_for_image_block": "true",
				"paddleocr_vl_markdown_ignore_labels":  " footnote , aside_text , ",
				"paddleocr_vl_repetition_penalty":      "1.1",
			},
			wantOCR:   true,
			wantLabel: []interface{}{"footnote", "aside_text"},
			wantPen:   1.1,
		},
		{
			name: "empty labels keep every block",
			overrides: map[string]string{
				"paddleocr_vl_markdown_ignore_labels": "",
			},
			wantOCR:   false,
			wantLabel: []interface{}{},
			wantPen:   1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			payloads := make(chan map[string]interface{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				var payload map[string]interface{}
				if err := json.Unmarshal(body, &payload); err != nil {
					t.Errorf("decode request body: %v", err)
				}
				payloads <- payload
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"errorCode":0,"result":{"layoutParsingResults":[]}}`)
			}))
			defer server.Close()

			overrides := map[string]string{"paddleocr_vl_endpoint": server.URL}
			for k, v := range tt.overrides {
				overrides[k] = v
			}
			reader := NewPaddleOCRVLReader(overrides)
			if _, err := reader.Read(context.Background(), &types.ReadRequest{
				FileName: "test.pdf", FileType: "pdf", FileContent: []byte("test"),
			}); err != nil {
				t.Fatal(err)
			}

			payload := <-payloads
			if got := payload["useOcrForImageBlock"]; got != tt.wantOCR {
				t.Errorf("useOcrForImageBlock = %#v, want %#v", got, tt.wantOCR)
			}
			if got := payload["markdownIgnoreLabels"]; !reflect.DeepEqual(got, tt.wantLabel) {
				t.Errorf("markdownIgnoreLabels = %#v, want %#v", got, tt.wantLabel)
			}
			if got := payload["repetitionPenalty"]; got != tt.wantPen {
				t.Errorf("repetitionPenalty = %#v, want %#v", got, tt.wantPen)
			}
		})
	}
}

// TestPaddleOCRVLCloudRecognitionSettingsUnchanged ensures the self-hosted
// recognition overrides do not alter the cloud request parameters.
func TestPaddleOCRVLCloudRecognitionSettingsUnchanged(t *testing.T) {
	reader := NewPaddleOCRVLCloudReader(map[string]string{
		"paddleocr_vl_use_ocr_for_image_block": "true",
		"paddleocr_vl_markdown_ignore_labels":  "",
		"paddleocr_vl_repetition_penalty":      "1.1",
	})
	payload := reader.optionalPayload()
	if got := payload["useOcrForImageBlock"]; got != false {
		t.Errorf("cloud useOcrForImageBlock = %#v, want false", got)
	}
	if got := payload["repetitionPenalty"]; got != 1 {
		t.Errorf("cloud repetitionPenalty = %#v, want 1", got)
	}
	wantLabels := []string{
		"header", "header_image", "footer", "footer_image",
		"number", "footnote", "aside_text",
	}
	if got := payload["markdownIgnoreLabels"]; !reflect.DeepEqual(got, wantLabels) {
		t.Errorf("cloud markdownIgnoreLabels = %#v, want %#v", got, wantLabels)
	}
}
