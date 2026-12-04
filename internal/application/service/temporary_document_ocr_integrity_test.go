package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

type temporaryOCRIntegrityVLM struct {
	text         string
	err          error
	ocrCalls     atomic.Int32
	captionCalls atomic.Int32
}

func (m *temporaryOCRIntegrityVLM) Predict(_ context.Context, _ [][]byte, prompt string) (string, error) {
	if strings.Contains(prompt, "description of the main content") {
		m.captionCalls.Add(1)
		return "valid diagram caption", nil
	}
	m.ocrCalls.Add(1)
	return m.text, m.err
}

func (*temporaryOCRIntegrityVLM) GetModelName() string { return "temporary-ocr-integrity" }
func (*temporaryOCRIntegrityVLM) GetModelID() string   { return "temporary-ocr-integrity" }

func TestTemporaryOCRFailureDoesNotBecomeCaption(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		err        error
		caption    bool
	}{
		{"unknown_request", "", errors.New("provider outcome unknown"), false},
		{"invalid_empty", "", nil, false},
		{"invalid_table", "| --- | --- |", nil, false},
		{"explicit_no_text", "No text content.", nil, true},
		{"valid_sparse", "IRQ_01=0007", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &temporaryOCRIntegrityVLM{text: tc.text, err: tc.err}
			s := &temporaryDocumentService{modelService: &fakeVLMModelService{model: m}}
			got := s.understandImagesWithVLM(t.Context(), "fixture", [][]byte{[]byte("image")}, false, true)
			require.EqualValues(t, 1, m.ocrCalls.Load())
			if tc.caption {
				require.EqualValues(t, 1, m.captionCalls.Load())
				require.Contains(t, got, "valid diagram caption")
				if tc.name == "valid_sparse" {
					require.Contains(t, got, tc.text)
				}
			} else {
				require.Zero(t, m.captionCalls.Load(), "failed OCR must not initiate another paid request")
				require.Empty(t, got)
			}
		})
	}
}

// Exercise the actual RemoteAPIVLM finish-reason guard through the temporary
// document service, rather than assuming its transcription context is marked.
func TestTemporaryOCRRejectsTruncatedRemoteText(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	secutils.ResetSSRFWhitelistForTest()
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{
				"index": 0, "message": map[string]any{"role": "assistant", "content": "IRQ_01=0007, 12.50%"},
				"finish_reason": "length",
			}},
		})
	}))
	defer server.Close()
	m, err := vlm.NewRemoteAPIVLM(&vlm.Config{
		BaseURL: server.URL, ModelName: "generic-vision", Provider: "generic",
	})
	require.NoError(t, err)
	var img bytes.Buffer
	require.NoError(t, png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	s := &temporaryDocumentService{modelService: &fakeVLMModelService{model: m}}
	got := s.applyImageUnderstanding(t.Context(), "png",
		types.TemporaryDocumentCreateOptions{VLMModelID: "fixture"}, img.Bytes(), nil, "![source](original.png)")
	require.Empty(t, got, "caller must retain original parsed body/images instead of a truncated enrichment")
	require.EqualValues(t, 1, calls.Load(), "no retry or caption replacement after truncated transcription")
}
