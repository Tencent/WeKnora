package core

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

type wikiIdentityHistoryKey struct{}

// WithWikiIdentityHistory supplies server-loaded identities, never caller
// configuration. Listing/fetching still verifies the current selected scope.
func WithWikiIdentityHistory(ctx context.Context, history []types.WikiPublishedIdentity) context.Context {
	return context.WithValue(ctx, wikiIdentityHistoryKey{}, append([]types.WikiPublishedIdentity(nil), history...))
}

func WikiIdentityHistory(ctx context.Context) []types.WikiPublishedIdentity {
	history, _ := ctx.Value(wikiIdentityHistoryKey{}).([]types.WikiPublishedIdentity)
	return history
}
