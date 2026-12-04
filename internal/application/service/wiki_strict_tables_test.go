package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiStrictExactEditGrantDoesNotSurviveDetach(t *testing.T) {
	ctx := types.WithWikiExactTableEdit(
		types.WithExecutionTenant(context.Background(), 1),
		"kb",
		"slug",
		3,
		"before",
		"after",
	)
	require.True(t, types.WikiExactTableEditMatches(ctx, "kb", "slug", 3, "before", "after"))
	require.False(t, types.WikiExactTableEditMatches(ctx, "kb", "slug", 4, "before", "after"))
	require.False(
		t,
		types.WikiExactTableEditMatches(logger.CloneContext(ctx), "kb", "slug", 3, "before", "after"),
	)
}
