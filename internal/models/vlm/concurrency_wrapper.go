package vlm

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"strings"

	"github.com/Tencent/WeKnora/internal/models/limiter"
)

// Multimodal enrichment (image OCR / caption) is a high-volume, slow background
// stage that hits the same provider budget as chat. Like chat, it must be
// governed at the client layer so an image-heavy ingestion storm can't burst
// the whole worker pool against one VLM provider. Only background worker
// calls are throttled.
type concurrencyVLM struct {
	inner VLM
	// limit is this model's configured per-model background cap; 0 falls back
	// to the process-wide default (see limiter.GateN).
	limit             int
	requestsPerMinute int
	key               string
}

func (w *concurrencyVLM) GetModelName() string { return w.inner.GetModelName() }
func (w *concurrencyVLM) GetModelID() string   { return w.inner.GetModelID() }

func (w *concurrencyVLM) Predict(ctx context.Context, imgBytes [][]byte, prompt string) (string, error) {
	return w.PredictWithOptions(ctx, imgBytes, prompt, nil)
}

// PredictWithOptions holds the same concurrency slot around the per-call
// variant, so a tuned request (e.g. an explicit thinking switch) is governed
// exactly like a plain one.
func (w *concurrencyVLM) PredictWithOptions(
	ctx context.Context, imgBytes [][]byte, prompt string, opts *PredictOptions,
) (string, error) {
	release := limiter.GateNamedN(ctx, w.key, w.inner.GetModelName(), w.limit)
	defer release()
	if err := limiter.WaitForRequest(ctx, w.key, w.requestsPerMinute); err != nil {
		return "", err
	}
	return w.inner.PredictWithOptions(ctx, imgBytes, prompt, opts)
}

// wrapVLMConcurrency installs the background concurrency and request pacing
// gates as the outermost VLM decorator. Always applied; a cheap passthrough when no limiter
// is installed or the call is interactive.
func wrapVLMConcurrency(v VLM, config *Config, err error) (VLM, error) {
	if err != nil || v == nil {
		return v, err
	}
	key := v.GetModelID()
	if key == "" {
		// Inline legacy configurations have no registry ID. Use the endpoint
		// and model to share a budget without exposing the URL or credentials.
		endpoint := strings.TrimRight(strings.TrimSpace(config.BaseURL), "/")
		key = fmt.Sprintf("legacy-vlm:%x", sha256.Sum256([]byte(endpoint+"\x00"+v.GetModelName())))
	}
	rate := config.RequestsPerMinute
	if rate <= 0 {
		rate = parseRequestsPerMinute(os.Getenv("VLM_REQUESTS_PER_MINUTE"))
	}
	return &concurrencyVLM{inner: v, key: key, limit: config.MaxConcurrency, requestsPerMinute: rate}, nil
}
