package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestURLImportImageProcessingOverrides(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Process map[string]json.RawMessage `json:"process_config"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]string{
			"image_attrs_enabled":   "false",
			"image_vector_enabled":  "false",
			"image_pipeline":        `"default"`,
			"image_pipeline_params": `{"caption_enabled":false}`,
			"image_actions":         `{"ocr":{"on":[{"prop":"contain.text","is":"block"}]}}`,
		} {
			if got := string(body.Process[key]); got != want {
				t.Errorf("%s = %s, want %s", key, got, want)
			}
		}
		if _, err := w.Write([]byte(`{"success":true,"data":{"id":"doc"}}`)); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	off, pipeline := false, "default"
	_, err := NewClient(server.URL).CreateKnowledgeFromURL(context.Background(), "kb", CreateKnowledgeFromURLRequest{
		URL: "https://example.org/image.png",
		ProcessConfig: &KnowledgeProcessOverrides{
			ImageAttrsEnabled:   &off,
			ImageVectorEnabled:  &off,
			ImagePipelineID:     &pipeline,
			ImagePipelineParams: map[string]any{"caption_enabled": false},
			ImageActions: &ImageActionsConfig{OCR: ImageOCRAction{
				On: []ImageAttrCondition{{Prop: "contain.text", Is: "block"}},
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}
