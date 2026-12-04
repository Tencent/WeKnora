package handler

import (
	"net/http"
	"strings"
	"testing"
)

func TestPreviewBudgetKeepsLegacyEstimateAndReportsCompleteInput(t *testing.T) {
	text := strings.Repeat("中", 345)
	legacyStatus, legacy := postPreview(t, map[string]any{
		"text":            text,
		"chunking_config": map[string]any{"chunk_size": 10000, "languages": []string{"en"}},
	})
	status, candidate := postPreview(t, map[string]any{
		"text": text, "document_title": "NTOS",
		"chunking_config": map[string]any{"chunk_size": 10000, "token_limit": 200, "languages": []string{"en"}},
	})
	if legacyStatus.Code != http.StatusOK || status.Code != http.StatusOK {
		t.Fatal("preview failed")
	}
	old := legacy["data"].(map[string]any)["chunks"].([]any)[0].(map[string]any)
	data := candidate["data"].(map[string]any)
	chunk := data["chunks"].([]any)[0].(map[string]any)
	if old["size_tokens_approx"] != chunk["size_tokens_approx"] {
		t.Fatal("legacy estimate changed meaning")
	}
	if chunk["embedding_input_runes"] != float64(350) {
		t.Fatalf("title was not counted: %v", chunk)
	}
	budget := data["budget"].(map[string]any)
	if budget["language"] != "en" || budget["tokenizer_validation"] != "not_verified" ||
		budget["state"] != "fits_approximate_allowance" {
		t.Fatalf("misleading budget diagnosis: %v", budget)
	}
}

func TestPreviewImpossibleBudgetRetainsSourceAndReportsBlocked(t *testing.T) {
	status, body := postPreview(t, map[string]any{
		"text": "00123 2026-12-03 12.50%", "document_title": strings.Repeat("标题", 100),
		"chunking_config": map[string]any{"token_limit": 10, "chunk_size": 1000},
	})
	if status.Code != http.StatusOK {
		t.Fatal("preview should retain the source and diagnose the conflict")
	}
	data := body["data"].(map[string]any)
	budget := data["budget"].(map[string]any)
	if budget["state"] != "blocked_required_context_retained" {
		t.Fatal("impossible budget claimed success")
	}
	chunks := data["chunks"].([]any)
	if len(chunks) != 1 || chunks[0].(map[string]any)["content"] != "00123 2026-12-03 12.50%" {
		t.Fatal("source changed on budget refusal")
	}
}
