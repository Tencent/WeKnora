package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestImageProcessOverridesOnImports(t *testing.T) {
	off, pipeline := false, "smartocr"
	overrides := &KnowledgeProcessOverrides{
		ImageAttrsEnabled: &off, ImageVectorEnabled: &off, ImagePipelineID: &pipeline,
		ImagePipelineParams: map[string]any{"caption_enabled": true},
		ImageActions: &ImageActionsConfig{OCR: ImageOCRAction{
			On: []ImageAttrCondition{{Prop: "contain.text", Is: "block"}},
		}},
	}
	want := map[string]any{
		"image_attrs_enabled": false, "image_vector_enabled": false, "image_pipeline": "smartocr",
		"image_pipeline_params": map[string]any{"caption_enabled": true},
		"image_actions": map[string]any{"ocr": map[string]any{
			"on": []any{map[string]any{"prop": "contain.text", "is": "block"}},
		}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		if r.URL.Path == "/api/v1/knowledge-bases/kb/knowledge/file" {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Error(err)
				return
			}
			if err := json.Unmarshal([]byte(r.FormValue("process_config")), &got); err != nil {
				t.Error(err)
				return
			}
		} else {
			var body struct {
				Process map[string]any `json:"process_config"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			got = body.Process
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("process_config = %#v, want %#v", got, want)
		}
		response := map[string]any{"success": true, "data": map[string]any{"id": "doc"}}
		if err := json.NewEncoder(w).Encode(response); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	file := filepath.Join(t.TempDir(), "doc.txt")
	if err := os.WriteFile(file, []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateKnowledgeFromFile(context.Background(), "kb", file, nil, nil, "", "", overrides); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateKnowledgeFromURL(context.Background(), "kb", CreateKnowledgeFromURLRequest{
		URL: "https://example.test/document.pdf", ProcessConfig: overrides,
	}); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(KnowledgeProcessOverrides{})
	if err != nil || string(encoded) != `{}` {
		t.Fatalf("unset overrides = %s, %v", encoded, err)
	}
}
