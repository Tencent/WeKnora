package vlm

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
)

// debugVLM wraps a VLM with LLM debug logging.
type debugVLM struct {
	inner VLM
}

func (d *debugVLM) Predict(ctx context.Context, imgBytes [][]byte, prompt string) (string, error) {
	return d.call(ctx, imgBytes, prompt, nil)
}

func (d *debugVLM) PredictWithOptions(
	ctx context.Context, imgBytes [][]byte, prompt string, opts *PredictOptions,
) (string, error) {
	return d.call(ctx, imgBytes, prompt, opts)
}

func (d *debugVLM) call(
	ctx context.Context, imgBytes [][]byte, prompt string, opts *PredictOptions,
) (string, error) {
	start := time.Now()
	result, err := d.inner.PredictWithOptions(ctx, imgBytes, prompt, opts)
	logVLMDebug(ctx, d.inner.GetModelName(), imgBytes, prompt, result, err, time.Since(start))
	return result, err
}

func (d *debugVLM) GetModelName() string { return d.inner.GetModelName() }
func (d *debugVLM) GetModelID() string   { return d.inner.GetModelID() }

// MultiContentDropsImages forwards the capability probe so wrappers stay
// transparent to the silent-image-loss check. Implementations without the
// probe read as "not filtered".
func (d *debugVLM) MultiContentDropsImages() bool {
	if p, ok := d.inner.(interface{ MultiContentDropsImages() bool }); ok {
		return p.MultiContentDropsImages()
	}
	return false
}

func logVLMDebug(ctx context.Context, model string, imgBytes [][]byte, prompt string, response string, callErr error, dur time.Duration) {
	if !logger.LLMDebugEnabled() {
		return
	}

	record := &logger.LLMCallRecord{
		CallType: "VLM",
		Model:    model,
		Duration: dur,
	}

	// Input section
	var inputBuf strings.Builder
	inputBuf.WriteString(fmt.Sprintf("Images: count=%d", len(imgBytes)))
	totalSize := 0
	for _, img := range imgBytes {
		totalSize += len(img)
	}
	inputBuf.WriteString(fmt.Sprintf(", total_size=%d bytes\n\n", totalSize))
	inputBuf.WriteString("[prompt]\n")
	inputBuf.WriteString(prompt)
	inputBuf.WriteString("\n")
	record.Sections = append(record.Sections, logger.RecordSection{Title: "Input", Content: inputBuf.String()})

	// Response section
	if response != "" {
		record.Sections = append(record.Sections, logger.RecordSection{
			Title:   "Response",
			Content: response,
		})
	}

	if callErr != nil {
		record.Error = callErr.Error()
	}
	logger.LLMDebugLog(ctx, record)
}
