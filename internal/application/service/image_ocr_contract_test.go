package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// This contract uses only pre-existing entry points so the identical file can
// establish real behavior failures on the accepted baseline.
func TestOCRValidationContract(t *testing.T) {
	table := "| ID | Percent | Date |\n| --- | --- | --- |\n| 0007 | 12.50% | 2026-12-03 |"
	for _, tc := range []struct {
		name, raw, want     string
		requestErr, invalid bool
	}{
		{name: "empty_response", raw: " \n", invalid: true},
		{name: "empty_table_skeleton", raw: "| --- | --- |\n| | |", invalid: true},
		{
			name:    "split_repetition",
			raw:     strings.Repeat("| ", 600) + "visible label\n" + strings.Repeat("Cancel ", 240),
			invalid: true,
		},
		{name: "request_error_clears_stale", requestErr: true, invalid: true},
		{name: "no_text", raw: "No text content."},
		{name: "wrapped_no_text", raw: "<p><strong>No text content.</strong></p>"},
		{
			name: "technical_identifiers",
			raw:  "0007 12.50% 2026-12-03 NTOS::IRQ_01",
			want: "0007 12.50% 2026-12-03 NTOS::IRQ_01",
		},
		{name: "structured_table", raw: table, want: table},
		{name: "single_number", raw: "3", want: "3"},
		{name: "single_symbol", raw: "\u00b1", want: "\u00b1"},
		{
			name: "short_real_repetition",
			raw:  strings.Repeat("Reset\n", 5),
			want: strings.TrimSpace(strings.Repeat("Reset\n", 5)),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &attrsFakeVLM{reply: func(string, int) (string, error) {
				if tc.requestErr {
					return "", errors.New("fixture unavailable")
				}
				return tc.raw, nil
			}}
			info := types.ImageInfo{}
			if tc.invalid {
				info.OCRText = "STALE_PREVIOUS_ATTEMPT"
			}
			out := types.JSONMap{"ocr_preview": "STALE_PREVIOUS_ATTEMPT"}
			err := (&ImageMultimodalService{}).runImageOCR(
				context.Background(), &types.ImageMultimodalPayload{}, model,
				[]byte("fixture"), &info, out, types.VLMConfig{},
			)
			require.Len(t, model.calls, 1, "validation must not request a second model response")
			if tc.invalid {
				require.Error(t, err, "unusable OCR must be an actual extraction failure")
				require.Empty(t, info.OCRText, "failed extraction must remove stale earlier text")
				require.NotContains(t, out, "ocr_preview")
				require.Equal(t, "failed", out["ocr_status"])
				require.NotEmpty(t, out["ocr_error_code"])
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.want, info.OCRText)
			}
		})
	}
}

type ocrValidationTracker struct {
	noopSpanTracker
	failed map[string]string
	done   map[string]types.JSONMap
}

func (t *ocrValidationTracker) LookupStage(context.Context, string, int, string) *Span {
	return &Span{Name: "multimodal"}
}

func (t *ocrValidationTracker) BeginSubSpan(_ context.Context, _ *Span, name, kind string, _ types.JSONMap) *Span {
	return &Span{Name: name, Kind: kind}
}

func (t *ocrValidationTracker) FailSpan(_ context.Context, s *Span, code, _ string, _ error) {
	t.failed[s.Name] = code
}

func (t *ocrValidationTracker) EndSpan(_ context.Context, s *Span, out types.JSONMap) {
	t.done[s.Name] = out
}

func TestOCRFailurePreservesCaptionWithoutReplay(t *testing.T) {
	for _, caption := range []bool{false, true} {
		for _, blank := range []bool{false, true} {
			t.Run(fmt.Sprintf("caption=%v/blank=%v", caption, blank), func(t *testing.T) {
				repo := &attrsChunkRepo{}
				svc := newAttrsTestService(&attrsFileService{body: []byte("fixture-image-bytes")}, repo)
				model := &attrsFakeVLM{reply: func(prompt string, _ int) (string, error) {
					if prompt == vlmOCRPrompt {
						if blank {
							return "No text content.", nil
						}
						return "| --- | --- |\n| | |", nil
					}
					return "Original valid caption", nil
				}}
				tracker := &ocrValidationTracker{failed: map[string]string{}, done: map[string]types.JSONMap{}}
				out := types.JSONMap{}
				err := svc.processImage(context.Background(), &types.ImageMultimodalPayload{
					ImageURL: "local://fixture.png", EnableOCR: true, EnableCaption: caption, Attempt: 1,
				}, model, types.VLMConfig{}, tracker, out)
				// Settle this known response without replaying a paid successful caption.
				require.NoError(t, err)
				if caption {
					require.Len(t, model.calls, 2)
					require.Len(t, repo.created, 1)
				} else {
					require.Len(t, model.calls, 1)
					require.Empty(t, repo.created)
				}
				for _, chunk := range repo.created {
					require.Equal(t, types.ChunkTypeImageCaption, chunk.ChunkType)
					require.Equal(t, "Original valid caption", chunk.Content)
				}
				if blank {
					require.Empty(t, tracker.failed)
					require.Equal(t, "no_text", out["ocr_status"])
				} else {
					require.Equal(t, "OCR_INVALID_OUTPUT", tracker.failed["multimodal.image[0].ocr"])
					require.NotContains(t, tracker.done, "multimodal.image[0].ocr")
					if caption {
						require.Equal(t, "partial_failure", out["outcome"])
					} else {
						require.Equal(t, "failed", out["outcome"])
						require.Equal(t, "OCR_INVALID_OUTPUT", tracker.failed["multimodal.image[0]"])
						require.NotContains(t, tracker.done, "multimodal.image[0]")
					}
				}
			})
		}
	}
}
