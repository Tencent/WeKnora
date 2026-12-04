package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestWikiTableGuardKeepsLiteralTechnicalIdentifiers(t *testing.T) {
	for _, identity := range []string{"foo_bar", "`foo_bar`", "**foo_bar**", "`foo*bar`"} {
		t.Run(identity, func(t *testing.T) {
			old := "| Field | Value |\n| --- | --- |\n| " + identity + " | 12 |\n"
			changed := "| Field | Value |\n| --- | --- |\n| foobar | 12 |\n"
			require.Len(t, wikiWriteMissingRowIdentities(old, changed), 1)
			ctx := types.WithWikiEditSource(t.Context(), types.WikiEditSourceAgent)
			require.ErrorIs(t, checkWikiWriteTableRows(ctx, old, changed), ErrWikiWriteDroppedTableRows)
		})
	}
}

func TestWikiShrinkGrantCannotCrossDetachedContext(t *testing.T) {
	ctx := types.WithWikiShrinkAllowed(types.WithExecutionTenant(t.Context(), 7))
	require.True(t, types.WikiShrinkAllowedFromContext(ctx))
	detached := logger.CloneContext(ctx)
	require.False(t, types.WikiShrinkAllowedFromContext(detached))
	require.Equal(t, uint64(7), types.MustTenantIDFromContext(detached))
	require.False(t, types.WikiShrinkAllowedFromContext(context.Background()))
}
