package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCreateKnowledgeFromFileParserRuleOverride(t *testing.T) {
	file := filepath.Join(t.TempDir(), "example.txt")
	if err := os.WriteFile(file, []byte("example document"), 0o600); err != nil {
		t.Fatal(err)
	}

	summaryDisabled, zero := false, 0
	for _, tc := range []struct {
		name      string
		overrides KnowledgeProcessOverrides
		want      string
	}{
		{name: "omitted inherits", want: `{}`},
		{
			name:      "old chunk size call still inherits overlap",
			overrides: KnowledgeProcessOverrides{ChunkingConfig: &ChunkingConfig{ChunkSize: 1024}},
			want:      `{"chunking_config":{"chunk_size":1024}}`,
		},
		{
			name: "sparse document fields preserve zero, false, empty and omitted",
			overrides: KnowledgeProcessOverrides{
				Chunking: &DocumentChunking{
					ChunkOverlap: &zero, EnableParentChild: &summaryDisabled, Languages: []string{},
				},
				Vision: &DocumentVision{ModelID: "vision"},
			},
			want: `{"chunking_config":{"chunk_overlap":0,"enable_parent_child":false,"languages":[]},` +
				`"vlm_config":{"model_id":"vision"}}`,
		},
		{
			name:      "explicit empty resets",
			overrides: KnowledgeProcessOverrides{ParserEngineRules: []ParserEngineRule{}},
			want:      `{"parser_engine_rules":[]}`,
		},
		{
			name: "explicit empty preserves other override fields",
			overrides: KnowledgeProcessOverrides{
				ParserEngineOverrides: map[string]string{"pdf_force_scanned": "true"},
				SummaryEnabled:        &summaryDisabled,
				ParserEngineRules:     []ParserEngineRule{},
			},
			want: `{"parser_engine_overrides":{"pdf_force_scanned":"true"},` +
				`"summary_enabled":false,"parser_engine_rules":[]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.FormValue("process_config"); got != tc.want {
					t.Errorf("process_config = %s, want %s", got, tc.want)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"success":true,"data":{"id":"document"}}`)
			}))
			defer server.Close()

			c := NewClient(server.URL)
			if _, err := c.CreateKnowledgeFromFile(context.Background(), "kb", file, nil, nil, "", "",
				&tc.overrides); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReparseDocumentSettings(t *testing.T) {
	for _, tc := range []struct {
		config *KnowledgeProcessOverrides
		want   string
	}{
		{nil, ""},
		{&KnowledgeProcessOverrides{}, `{"process_config":{}}`},
		{
			&KnowledgeProcessOverrides{VLMConfig: &VLMConfig{ModelID: "vision", Enabled: true}},
			`{"process_config":{"vlm_config":{"enabled":true,"model_id":"vision"}}}`,
		},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != tc.want {
				t.Errorf("body %q, want %q, err %v", body, tc.want, err)
			}
			_, _ = io.WriteString(w, `{"success":true,"data":{"id":"document"}}`)
		}))
		_, err := NewClient(server.URL).ReparseKnowledgeWithConfig(context.Background(), "doc", tc.config)
		server.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestDocumentSettingsRoundTripAndManualPublication(t *testing.T) {
	raw := `{
		"vlm_config":{"model_id":"vision"},
		"chunking_config":{"chunk_overlap":0},
		"asr_config":{"language":"zh"},
		"question_generation_config":{"question_count":4},
		"extract_config":{"tags":[]},
		"image_vector_enabled":false,
		"image_pipeline":"smartocr",
		"image_pipeline_params":{"enabled":false}
	}`
	var settings KnowledgeProcessOverrides
	var want map[string]any
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(raw), &want); err != nil {
		t.Fatal(err)
	}
	if settings.Vision == nil || settings.Chunking == nil ||
		settings.Vision.Enabled != nil || settings.Chunking.ChunkOverlap == nil {
		t.Fatal("lost sparse settings")
	}
	if settings.VLMConfig == nil || settings.VLMConfig.ModelID != "vision" ||
		settings.ChunkingConfig == nil || settings.ChunkingConfig.ChunkOverlap != 0 ||
		settings.ASRConfig == nil || settings.ASRConfig.Language != "zh" ||
		settings.QuestionGenerationConfig == nil || settings.QuestionGenerationConfig.QuestionCount != 4 ||
		settings.ExtractConfig == nil || settings.ExtractConfig.Tags == nil {
		t.Fatalf("legacy compatibility fields not populated on unmarshal: %#v", settings)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Status  string         `json:"status"`
			Process map[string]any `json:"process_config"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if !reflect.DeepEqual(body.Process, want) {
			t.Errorf("settings changed: %#v", body.Process)
		}
		if r.URL.Path != "/api/v1/knowledge/doc/reparse" && body.Status != "publish" {
			t.Errorf("status = %q, path %s", body.Status, r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"success":true,"data":{"id":"doc"}}`)
	}))
	defer server.Close()
	c := NewClient(server.URL)
	if _, err := c.ReparseKnowledgeWithConfig(t.Context(), "doc", &settings); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateManualKnowledge(t.Context(), "kb", &CreateManualKnowledgeRequest{
		Status: "publish", Content: "手册", ProcessConfig: &settings,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateManualKnowledge(t.Context(), "doc", &UpdateManualKnowledgeRequest{
		Status: "publish", Content: "新版", ProcessConfig: &settings,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateManualKnowledge(t.Context(), "doc", &UpdateManualKnowledgeRequest{
		Content: "未发布", ProcessConfig: &settings,
	}); err == nil {
		t.Fatal("silently created a draft")
	}

	// Legacy SDK callers editing decoded legacy fields must not have edits discarded.
	var edited KnowledgeProcessOverrides
	if err := json.Unmarshal([]byte(raw), &edited); err != nil {
		t.Fatal(err)
	}
	edited.VLMConfig.ModelID = "updated-vision"
	encoded, err := json.Marshal(edited)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	vlm, _ := got["vlm_config"].(map[string]any)
	if vlm["model_id"] != "updated-vision" {
		t.Fatalf("legacy field edit discarded after unmarshal: %s", encoded)
	}
}
