package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestGetKnowledgeBaseRetainsConfigurationAndOwnership(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/knowledge-bases/kb-1" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"data": map[string]any{
				"id":                         "kb-1",
				"asr_config":                 map[string]any{"enabled": true, "model_id": "asr-1", "language": "zh"},
				"question_generation_config": map[string]any{"enabled": true, "question_count": 3},
				"storage_backend_id":         "backend-1",
				"vector_store_id":            "store-1",
				"creator_id":                 "user-1",
				"creator_name":               "Ada",
				"pinned_at":                  "2026-12-01T10:00:00Z",
				"share_count":                4,
			},
		}); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	kb, err := NewClient(srv.URL).GetKnowledgeBase(context.Background(), "kb-1")
	if err != nil {
		t.Fatal(err)
	}

	if kb.ASRConfig == nil {
		t.Fatal("asr_config was dropped")
	}
	if !kb.ASRConfig.Enabled || kb.ASRConfig.ModelID != "asr-1" || kb.ASRConfig.Language != "zh" {
		t.Errorf("asr_config = %#v", kb.ASRConfig)
	}

	if kb.QuestionGenerationConfig == nil {
		t.Fatal("question_generation_config was dropped")
	}
	if !kb.QuestionGenerationConfig.Enabled || kb.QuestionGenerationConfig.QuestionCount != 3 {
		t.Errorf("question_generation_config = %#v", kb.QuestionGenerationConfig)
	}

	if kb.StorageBackendID == nil || *kb.StorageBackendID != "backend-1" {
		t.Errorf("storage_backend_id = %v", kb.StorageBackendID)
	}
	if kb.VectorStoreID == nil || *kb.VectorStoreID != "store-1" {
		t.Errorf("vector_store_id = %v", kb.VectorStoreID)
	}
	if kb.CreatorID != "user-1" || kb.CreatorName != "Ada" {
		t.Errorf("creator = %q/%q", kb.CreatorID, kb.CreatorName)
	}
	if kb.ShareCount != 4 {
		t.Errorf("share_count = %d", kb.ShareCount)
	}
	if kb.PinnedAt == nil || !kb.PinnedAt.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("pinned_at = %v", kb.PinnedAt)
	}
}
