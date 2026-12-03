package chatpipeline

import "context"

type requiredSearchKey struct{}

// WithRequiredSearch prevents operational search failures from being scored as
// successful partial or keyword-degraded retrieval. Interactive callers retain
// their existing fallback policy. This context grants no document access.
func WithRequiredSearch(ctx context.Context) context.Context {
	return context.WithValue(ctx, requiredSearchKey{}, true)
}

func requiredSearch(ctx context.Context) bool {
	required, _ := ctx.Value(requiredSearchKey{}).(bool)
	return required
}
