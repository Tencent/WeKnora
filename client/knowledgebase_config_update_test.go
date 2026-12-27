package client

import (
	"encoding/json"
	"strings"
	"testing"
)

// An update that only changes chunking must not mention
// image_processing_config at all. The server replaces the whole image
// configuration with any object it receives, so sending the zero value
// used to clear the pipeline settings configured in the web UI.
func TestUpdateChunkingOnlyOmitsImageProcessingConfig(t *testing.T) {
	body, err := json.Marshal(UpdateKnowledgeBaseRequest{
		Name: "kb",
		Config: &KnowledgeBaseConfig{
			ChunkingConfig: ChunkingConfig{ChunkSize: 768, ChunkOverlap: 80},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "image_processing_config") {
		t.Fatalf("chunking-only update sent image_processing_config: %s", body)
	}
	for _, key := range []string{"wiki_config", "profile_config", "asr_config", "question_generation_config"} {
		if strings.Contains(string(body), key) {
			t.Fatalf("chunking-only update sent %s: %s", key, body)
		}
	}
}

// When image settings are set, every server field must survive the
// round-trip instead of being dropped by the client struct.
func TestImageProcessingConfigRoundTrip(t *testing.T) {
	var kb KnowledgeBase
	if err := json.Unmarshal([]byte(`{
  "image_processing_config": {
    "model_id": "vlm-1",
    "image_actions": {"ocr": {"on": [{"prop": "contain.text", "is": "block"}]}},
    "image_attrs_enabled": true,
    "image_pipeline": "smartocr",
    "image_pipeline_params": {"smartocr.ocr_enabled": true},
    "image_vector_enabled": true
  }
}`), &kb); err != nil {
		t.Fatal(err)
	}
	img := kb.ImageProcessingConfig
	if img.ModelID != "vlm-1" || !img.ImageAttrsEnabled ||
		img.ImagePipelineID != "smartocr" || !img.ImageVectorEnabled {
		t.Fatalf("image config fields dropped: %+v", img)
	}
	if img.ImageActions == nil || len(img.ImageActions.OCR.On) != 1 ||
		img.ImageActions.OCR.On[0].Prop != "contain.text" {
		t.Fatalf("image_actions dropped: %+v", img.ImageActions)
	}
	if img.ImagePipelineParams["smartocr.ocr_enabled"] != true {
		t.Fatalf("image_pipeline_params dropped: %v", img.ImagePipelineParams)
	}

	body, err := json.Marshal(UpdateKnowledgeBaseRequest{
		Config: &KnowledgeBaseConfig{ImageProcessingConfig: &img},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"image_pipeline":"smartocr"`,
		`"image_attrs_enabled":true`,
		`"image_vector_enabled":true`,
		`"contain.text"`,
		`"smartocr.ocr_enabled":true`,
	} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("update body missing %s: %s", want, body)
		}
	}
}
