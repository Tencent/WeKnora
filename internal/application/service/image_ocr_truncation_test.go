package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/vlm"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestOCRTruncationRetainsTypedFailureWithoutReplay(t *testing.T) {
	model := &attrsFakeVLM{reply: func(string, int) (string, error) {
		return "", fmt.Errorf("fixture: %w", vlm.ErrTruncatedCompletion)
	}}
	info := types.ImageInfo{OCRText: "STALE"}
	out := types.JSONMap{}
	err := (&ImageMultimodalService{}).runImageOCR(
		context.Background(), &types.ImageMultimodalPayload{}, model,
		[]byte("fixture"), &info, out, types.VLMConfig{},
	)
	require.ErrorIs(t, err, vlm.ErrTruncatedCompletion)
	require.Equal(t, "OCR_TRUNCATED", out["ocr_error_code"])
	require.Equal(t, "failed", out["ocr_status"])
	require.Empty(t, info.OCRText)
	require.NotContains(t, out, "ocr_preview")
	require.Len(t, model.calls, 1)
}
