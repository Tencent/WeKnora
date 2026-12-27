package api

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// UsageObserver carries usage through protocols whose public results only
// expose vectors/text. Retry runs synchronously before another paid attempt.
type UsageObserver interface {
	Observe(types.TokenUsage)
	Retry(error) error
}

type usageObserverKey struct{}

// WithUsageObserver attaches an observer to one invocation.
func WithUsageObserver(ctx context.Context, o UsageObserver) context.Context {
	return context.WithValue(ctx, usageObserverKey{}, o)
}

// ObserveUsage forwards provider-reported counters when metering is enabled.
func ObserveUsage(ctx context.Context, u types.TokenUsage) {
	if o, ok := ctx.Value(usageObserverKey{}).(UsageObserver); ok {
		o.Observe(u)
	}
}

// BeforeRetry settles the previous attempt and checks the new reservation.
func BeforeRetry(ctx context.Context, err error) error {
	if o, ok := ctx.Value(usageObserverKey{}).(UsageObserver); ok {
		return o.Retry(err)
	}
	return nil
}

// EmbeddingUsage collects the different token fields used by embedding APIs.
type EmbeddingUsage struct {
	Prompt int `json:"prompt_tokens"`
	Input  int `json:"input_tokens"`
	Total  int `json:"total_tokens"`
}

// Record counts input-only embedding tokens once.
func (u EmbeddingUsage) Record(ctx context.Context) {
	n := max(u.Input, u.Prompt, u.Total)
	if n > 0 {
		ObserveUsage(ctx, types.TokenUsage{PromptTokens: n, TotalTokens: n})
	}
}

// BatchMeter runs once per request after the vendor's text or image limits
// have been applied. Each parallel sub-batch has its own observer and budget.
type BatchMeter func(
	ctx context.Context, query string, texts []string, images int, send func(context.Context) error,
) error

type batchMeterKey struct{}

// WithBatchMeter attaches the workspace's metering function to a batch operation.
func WithBatchMeter(ctx context.Context, meter BatchMeter) context.Context {
	return context.WithValue(ctx, batchMeterKey{}, meter)
}

// RunBatch wraps one upstream invocation without changing its result type.
func RunBatch[T any](
	ctx context.Context, query string, texts []string, images int, send func(context.Context) (T, error),
) (T, error) {
	meter, ok := ctx.Value(batchMeterKey{}).(BatchMeter)
	if !ok {
		return send(ctx)
	}
	var out T
	err := meter(ctx, query, texts, images, func(sub context.Context) error {
		var err error
		out, err = send(sub)
		return err
	})
	return out, err
}
