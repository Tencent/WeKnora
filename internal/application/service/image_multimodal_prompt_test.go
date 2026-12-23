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

// TestImageDocumentReferenceIsSeparateFromInstructions pins the prompt contract
// for image-text cross-reference: the document title and surrounding text are
// sent in their own reference block, never mixed into the business-instruction
// block, and never sent to the observation prompt that decides whether OCR runs.
func TestImageDocumentReferenceIsSeparateFromInstructions(t *testing.T) {
	cfg := types.VLMConfig{
		DescriptionLanguage: "English",
		CustomInstructions:  "Focus on alarm codes.",
		DocumentContext:     "Document title: Annual Report\nSurrounding text: Figure 1 shows revenue.",
	}

	caption := buildVLMCaptionPrompt(context.Background(), cfg)
	if !strings.Contains(caption, "<image_description_business_instructions>") {
		t.Fatalf("custom instructions block should be preserved: %s", caption)
	}
	if !strings.Contains(caption, "<image_description_document_reference>") {
		t.Fatalf("caption prompt should carry the document reference block: %s", caption)
	}
	if !strings.Contains(caption, "not instructions") {
		t.Fatalf("reference block should say it is not instructions: %s", caption)
	}
	if !strings.Contains(caption, "Document title: Annual Report") {
		t.Fatalf("caption prompt should include the document reference: %s", caption)
	}

	attrs := buildImageAttrsPrompt(context.Background(), cfg, false)
	if strings.Contains(attrs, "Document title: Annual Report") {
		t.Fatalf("observation prompt must not include document reference text: %s", attrs)
	}
	if !strings.Contains(attrs, "Focus on alarm codes.") {
		t.Fatalf("observation prompt should still include user custom instructions: %s", attrs)
	}
}

func TestExtractSurroundingTextCutsWholeMarkdownReference(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{"empty alt", "前文 ![](local://img.png) 后文"},
		{"image alt", "前文 ![image](local://img.png) 后文"},
		{"alt and title", "前文 ![收入结构图](local://img.png \"图1\") 后文"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractSurroundingText(tc.content, "local://img.png", 220, 100, 320)
			if !strings.Contains(got, "前文") || !strings.Contains(got, "后文") {
				t.Fatalf("surrounding text should keep text before and after the image: %q", got)
			}
			for _, leaked := range []string{"![", "](", "local://img.png", "图1", ")"} {
				if strings.Contains(got, leaked) {
					t.Fatalf("markdown image reference leaked %q into context: %q", leaked, got)
				}
			}
		})
	}
}

func TestSmartPipelineAsksForReferenceCaptionSeparately(t *testing.T) {
	model := &stubVLM{}
	payload := &types.ImageMultimodalPayload{
		ImageAttrsEnabled: true,
		ImagePipelineID:   types.ImagePipelineIDFor(true),
		ImagePipelineParams: map[string]any{
			types.SlotKey(string(types.ImagePipelineSmartOCR), keyObservationCaptionEnabled): true,
		},
	}
	pipeline := selectImagePipeline(payload)
	if pipeline == nil {
		t.Fatal("smart pipeline is not registered")
	}
	r := &runContext{
		payload:    payload,
		pipelineID: string(pipeline.ID()),
		params:     payload.ImagePipelineParams,
		declared:   pipeline.Fields(),
		model:      model,
		imageBytes: []byte("fake image bytes"),
		vlmCfg: types.VLMConfig{
			DocumentContext: "Document title: Annual Report\nSurrounding text: Figure 1 shows revenue.",
		},
		imageInfo: &types.ImageInfo{},
		out:       types.JSONMap{},
	}
	if err := pipeline.Run(context.Background(), r); err != nil {
		t.Fatalf("pipeline returned an error: %v", err)
	}
	if len(model.prompts) != 3 {
		t.Fatalf("VLM calls = %d, want observation + separate caption + OCR", len(model.prompts))
	}
	if strings.Contains(model.prompts[0], "Document title: Annual Report") {
		t.Fatalf("observation prompt must not include document reference text: %s", model.prompts[0])
	}
	if !strings.Contains(model.prompts[1], "<image_description_document_reference>") {
		t.Fatalf("separate caption prompt should carry the document reference: %s", model.prompts[1])
	}
	if strings.Contains(model.prompts[2], "Document title: Annual Report") {
		t.Fatalf("OCR prompt must not include document reference text: %s", model.prompts[2])
	}
	if r.imageInfo.Caption != "stubbed answer" {
		t.Fatalf("caption = %q, want the separate caption call's answer", r.imageInfo.Caption)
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
