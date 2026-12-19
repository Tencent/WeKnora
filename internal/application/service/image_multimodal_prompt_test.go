package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestBuildVLMCaptionPrompt(t *testing.T) {
	t.Run("uses configured language and custom instructions", func(t *testing.T) {
		got := buildVLMCaptionPrompt(context.Background(), types.VLMConfig{
			DescriptionLanguage: "English",
			CustomInstructions:  "Focus on alarm codes.",
		})
		if !strings.Contains(got, "in English") || !strings.Contains(got, "Focus on alarm codes.") {
			t.Fatalf("unexpected prompt: %s", got)
		}
	})

	t.Run("defaults to context language", func(t *testing.T) {
		ctx := context.WithValue(context.Background(), types.LanguageContextKey, "ko-KR")
		got := buildVLMCaptionPrompt(ctx, types.VLMConfig{})
		if !strings.Contains(got, "in Korean") {
			t.Fatalf("unexpected prompt: %s", got)
		}
	})
}

// TestVLMOCRPromptExcludesCustomInstructions pins the OCR-side half of the
// prompt contract: knowledge base custom instructions may shape *how images
// are described* (caption prompt) but must never reach the OCR prompt, where
// free-form business rules compete with the "No text content" output contract
// and produce poisoned image_ocr child chunks.
func TestVLMOCRPromptExcludesCustomInstructions(t *testing.T) {
	const marker = "UNIQUE_BUSINESS_MARKER_8f3a"
	cfg := types.VLMConfig{CustomInstructions: "For images without text output " + marker}

	for _, sourceType := range []string{"", "scanned_pdf"} {
		got := buildVLMOCRPrompt(sourceType, cfg)
		if strings.Contains(got, marker) {
			t.Fatalf("OCR prompt for source %q leaked custom instructions: %s", sourceType, got)
		}
		if !strings.Contains(got, "No text content") {
			t.Fatalf("OCR prompt for source %q lost the No text content contract: %s", sourceType, got)
		}
	}

	if got := buildVLMOCRPrompt("scanned_pdf", cfg); got != vlmOCRScannedPDFPrompt {
		t.Fatalf("scanned_pdf source must use the scanned-PDF prompt verbatim")
	}
	if got := buildVLMOCRPrompt("regular", cfg); got != vlmOCRPrompt {
		t.Fatalf("regular source must use the default OCR prompt verbatim")
	}

	// The caption path keeps its custom instructions — only the OCR append was
	// removed.
	caption := buildVLMCaptionPrompt(context.Background(), cfg)
	if !strings.Contains(caption, marker) {
		t.Fatalf("caption prompt should still carry custom instructions: %s", caption)
	}
}

func TestContextWindow(t *testing.T) {
	cases := []struct {
		name                 string
		value                any
		before, after, total int
	}{
		{"default preset", "320", 213, 107, 320},
		{"short preset", "120", 80, 40, 120},
		{"long preset", "1200", 800, 400, 1200},
		{"number from JSON", float64(640), 426, 214, 640},
		{"unparseable falls back", "not-a-number", 213, 107, 320},
		{"below floor is clamped", "10", 26, 14, 40},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before, after, total := contextWindow(tc.value)
			if before != tc.before || after != tc.after || total != tc.total {
				t.Fatalf("contextWindow(%v) = %d/%d/%d, want %d/%d/%d",
					tc.value, before, after, total, tc.before, tc.after, tc.total)
			}
		})
	}
}

func TestExtractSurroundingTextUsesConfiguredWindow(t *testing.T) {
	content := "第一章 公司概况。图1 收入结构 ![](local://img.png) 数据来源：年度报告。"
	got := extractSurroundingText(content, "local://img.png", 220, 100, 320)
	if strings.Contains(got, "![](") {
		t.Fatalf("markdown image reference should be stripped: %s", got)
	}
	if !strings.Contains(got, "第一章") || !strings.Contains(got, "数据来源") {
		t.Fatalf("surrounding text should keep the text before and after the image: %s", got)
	}

	// A zero window means the setting is off, not "read the whole chunk".
	if got := extractSurroundingText(content, "local://img.png", 0, 0, 0); got != "" {
		t.Fatalf("zero window should yield no context, got %q", got)
	}

	// An unlocatable image falls back to the head of the chunk.
	got = extractSurroundingText(content, "local://missing.png", 220, 100, 10)
	if !strings.HasPrefix(got, "第一章 公司概况。") || strings.Contains(got, "数据来源") {
		t.Fatalf("fallback window should be the first 10 runes, got %q", got)
	}
}
