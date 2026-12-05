package docparser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

func TestMinerULegacyReadRejectsResponsesWithoutCompletedDocument(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(func() { utils.SetSSRFWhitelistFromRaw("") })

	for _, tc := range []struct {
		name         string
		body         string
		fileType     string
		wantMarkdown string
	}{
		{"empty result", `{"results":{}}`, "pdf", ""},
		{"task acknowledgement", `{"task_id":"fixture-task","status":"pending"}`, "pdf", ""},
		{"blank Markdown", `{"results":{"fixture":{"md_content":"  \n","images":{}}}}`, "pdf", ""},
		{"completed result", `{"results":{"fixture":{"md_content":"fixture output"}}}`, "pdf", "fixture output"},
		{"original image retained", `{"results":{}}`, "png", "images/fixture.png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/health":
					http.NotFound(w, r)
				case "/file_parse":
					if r.FormValue("backend") != "hybrid-auto-engine" || r.FormValue("parse_method") != "auto" {
						http.Error(w, "expected Hybrid backend and auto OCR mode", http.StatusBadRequest)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(tc.body))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			reader := NewMinerUReader(map[string]string{
				"mineru_endpoint":     server.URL,
				"mineru_model":        "hybrid-auto-engine",
				"mineru_parse_method": "auto",
			})
			content := []byte("synthetic PDF content")
			if tc.fileType == "png" {
				content = createTestPNG(16, 16)
			}
			result, err := reader.Read(context.Background(), &types.ReadRequest{
				FileName: "fixture." + tc.fileType, FileType: tc.fileType, FileContent: content,
			})
			if tc.wantMarkdown != "" {
				if err != nil || result == nil || !strings.Contains(result.MarkdownContent, tc.wantMarkdown) {
					t.Fatalf("Read() = %#v, %v; want Markdown containing %q", result, err, tc.wantMarkdown)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "legacy /file_parse did not return a completed document") {
				t.Fatalf("Read() = %#v, %v; want explicit legacy result error", result, err)
			}
			if result != nil {
				t.Fatalf("unexpected result returned after parse failure: %#v", result)
			}
		})
	}
}
