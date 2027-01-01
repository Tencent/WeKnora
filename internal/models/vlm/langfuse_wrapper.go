package vlm

import (
	"context"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
)

// langfuseVLM wraps a VLM and reports each Predict call as a Langfuse
// generation. The raw image bytes are NOT uploaded — Langfuse traces are
// designed for text. We include image count and total byte size in the
// metadata, plus the text prompt, which matches how Langfuse's own VLM
// integrations report multimodal calls.
type langfuseVLM struct {
	inner VLM
}

func (l *langfuseVLM) GetModelName() string { return l.inner.GetModelName() }
func (l *langfuseVLM) GetModelID() string   { return l.inner.GetModelID() }

func (l *langfuseVLM) Predict(ctx context.Context, imgBytes [][]byte, prompt string) (string, error) {
	return l.PredictWithOptions(ctx, imgBytes, prompt, nil)
}

func (l *langfuseVLM) PredictWithOptions(
	ctx context.Context, imgBytes [][]byte, prompt string, opts *PredictOptions,
) (string, error) {
	mgr := langfuse.GetManager()
	if !mgr.Enabled() {
		return l.inner.PredictWithOptions(ctx, imgBytes, prompt, opts)
	}

	totalImgSize := 0
	for _, b := range imgBytes {
		totalImgSize += len(b)
	}

	genCtx, gen := mgr.StartGeneration(ctx, langfuse.GenerationOptions{
		Name:  "vlm.predict",
		Model: l.inner.GetModelName(),
		Input: map[string]interface{}{
			"prompt":      prompt,
			"image_count": len(imgBytes),
		},
		Metadata: map[string]interface{}{
			"model_id":          l.inner.GetModelID(),
			"image_count":       len(imgBytes),
			"image_bytes_total": totalImgSize,
		},
	})

	observer := &vlmUsageObserver{parent: genCtx}
	result, err := l.inner.PredictWithOptions(api.WithUsageObserver(genCtx, observer), imgBytes, prompt, opts)

	// Keep the text estimate local to Langfuse when the provider omits usage.
	u := observer.usage
	if u.PromptTokens == 0 && u.CompletionTokens == 0 && u.TotalTokens == 0 {
		u.PromptTokens = len([]rune(prompt))/4 + 1
		u.CompletionTokens = len([]rune(result)) / 4
		u.TotalTokens = u.PromptTokens + u.CompletionTokens
	}
	gen.Finish(result, &langfuse.TokenUsage{
		Input:      u.PromptTokens,
		Output:     u.CompletionTokens,
		Total:      u.TotalTokens,
		CacheRead:  u.CacheReadTokens,
		CacheWrite: u.CacheWriteTokens,
		CacheMiss:  u.CacheMissTokens,
		Unit:       "TOKENS",
	}, err)
	return result, err
}

// WithUsageObserver replaces the outer observer. Forward each report and
// retry decision to the original meter while tracing this prediction.
type vlmUsageObserver struct {
	parent context.Context
	usage  types.TokenUsage
}

func (o *vlmUsageObserver) Observe(u types.TokenUsage) {
	o.usage.Accumulate(u)
	api.ObserveUsage(o.parent, u)
}

func (o *vlmUsageObserver) Retry(err error) error {
	return api.BeforeRetry(o.parent, err)
}

// wrapVLMLangfuse applies the Langfuse decorator when the manager is enabled.
func wrapVLMLangfuse(v VLM, err error) (VLM, error) {
	if err != nil || v == nil {
		return v, err
	}
	if !langfuse.GetManager().Enabled() {
		return v, nil
	}
	return &langfuseVLM{inner: v}, nil
}
